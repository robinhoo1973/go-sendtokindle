package sendtokindle

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// APIError is a non-200 response from Amazon.
type APIError struct {
	Status int
	Host   string
	Path   string
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("stk: HTTP %d from %s%s: %s", e.Status, e.Host, e.Path, e.Body)
}

// ---------------------------------------------------------------- request signing

// digest signs a request, producing the X-ADP-Request-Digest header value.
//
// The scheme is PKCS#1 v1.5 over a bare SHA-256 digest — no ASN.1 DigestInfo prefix —
// which is what crypto.Hash(0) selects. Substituting crypto.SHA256 prepends the DigestInfo
// header and Amazon rejects the request with a generic "Couldn't decrypt the request's
// signature" 403. See docs/adr/0003-signature-over-bare-digest.md.
func (c *Client) digest(method, path, body string) (string, error) {
	date := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	sum := sha256.Sum256([]byte(strings.Join(
		[]string{method, path, date, body, c.cred.ADPToken}, "\n")))

	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.Hash(0), sum[:])
	if err != nil {
		return "", fmt.Errorf("stk: signing request: %w", err)
	}
	return base64.StdEncoding.EncodeToString(sig) + ":" + date, nil
}

// ---------------------------------------------------------------- registration

func exchangeToken(ctx context.Context, o *options, code, verifier string) (string, error) {
	body, err := json.Marshal(map[string]string{
		"app_name":             "Unknown",
		"client_domain":        "DeviceLegacy",
		"client_id":            clientID,
		"code_algorithm":       "SHA-256",
		"code_verifier":        verifier,
		"requested_token_type": "access_token",
		"source_token":         code,
		"source_token_type":    "authorization_code",
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+tokenHost+"/auth/token", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("x-amzn-identity-auth-domain", tokenHost)
	req.Header.Set("User-Agent", "Mozilla/5.0")

	b, err := send(o.http, req)
	if err != nil {
		return "", err
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return "", fmt.Errorf("stk: decoding token response: %w", err)
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("stk: no access_token in response: %s", truncate(b))
	}
	return out.AccessToken, nil
}

func registerDevice(ctx context.Context, o *options, accessToken string) (credential, error) {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version='1.0' encoding='UTF-8'?><request><parameters>`)
	for _, f := range []struct{ tag, val string }{
		{"deviceType", deviceType},
		{"deviceSerialNumber", o.serial},
		{"pid", productID},
		{"authToken", accessToken},
		{"authTokenType", "AccessToken"},
		{"softwareVersion", softwareVer},
		{"os_version", o.osVersion},
		{"device_model", o.deviceName},
	} {
		buf.WriteString("<" + f.tag + ">")
		xml.EscapeText(&buf, []byte(f.val))
		buf.WriteString("</" + f.tag + ">")
	}
	buf.WriteString(`</parameters></request>`)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+firsHost+"/FirsProxy/registerDeviceWithToken", bytes.NewReader(buf.Bytes()))
	if err != nil {
		return credential{}, err
	}
	req.Header.Set("Content-Type", "text/xml")
	req.Header.Set("Accept-Language", "en-US,*")
	req.Header.Set("User-Agent", "Mozilla/5.0")

	b, err := send(o.http, req)
	if err != nil {
		return credential{}, err
	}

	var resp struct {
		PrivateKey string `xml:"device_private_key"`
		ADPToken   string `xml:"adp_token"`
		Name       string `xml:"name"`
		DeviceName string `xml:"user_device_name"`
		HomeRegion string `xml:"home_region"`
	}
	if err := xml.Unmarshal(b, &resp); err != nil {
		return credential{}, fmt.Errorf("stk: decoding registration response: %w", err)
	}
	if resp.ADPToken == "" || resp.PrivateKey == "" {
		return credential{}, fmt.Errorf("stk: incomplete registration response: %s", truncate(b))
	}
	return credential{
		Version: 1, PrivateKey: resp.PrivateKey, ADPToken: resp.ADPToken,
		Serial: o.serial, DeviceName: resp.DeviceName,
		AccountName: resp.Name, HomeRegion: resp.HomeRegion,
	}, nil
}

// ---------------------------------------------------------------- delivery

// Devices lists the Kindle devices and reading apps registered to the account.
func (c *Client) Devices(ctx context.Context) ([]OwnedDevice, error) {
	var out struct {
		Owned []OwnedDevice `json:"ownedDevices"`
	}
	if err := c.call(ctx, c.endpoint.devices(), &out); err != nil {
		return nil, err
	}
	return out.Owned, nil
}

// Send delivers one document and returns the SKU Amazon assigns it.
//
// Delivery is three steps: request an upload URL, stream the bytes to it, then instruct
// Amazon to convert and deliver. A failure part-way leaves no document on any device.
func (c *Client) Send(ctx context.Context, doc Document) (string, error) {
	if doc.Size <= 0 {
		return "", fmt.Errorf("stk: document size must be positive, got %d", doc.Size)
	}
	if doc.Format == "" {
		return "", fmt.Errorf("stk: document format is required")
	}

	targets := doc.Targets
	if len(targets) == 0 {
		owned, err := c.Devices(ctx)
		if err != nil {
			return "", err
		}
		for _, d := range owned {
			targets = append(targets, d.Serial)
		}
		if len(targets) == 0 {
			return "", fmt.Errorf("stk: account has no devices to deliver to")
		}
	}

	var up struct {
		UploadURL string `json:"uploadUrl"`
		STKToken  string `json:"stkToken"`
	}
	if err := c.call(ctx, c.endpoint.uploadURL(doc.Size), &up); err != nil {
		return "", err
	}

	if err := c.upload(ctx, up.UploadURL, doc); err != nil {
		return "", err
	}

	var res struct {
		SKU string `json:"sku"`
	}
	if err := c.call(ctx, c.endpoint.send(doc, targets, up.STKToken), &res); err != nil {
		return "", err
	}
	return res.SKU, nil
}

// Deregister removes this device from the account, invalidating the credential. Content
// already delivered is left in place.
func (c *Client) Deregister(ctx context.Context) error {
	const path = "/FirsProxy/disownFiona?contentDeleted=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+firsHost+path, nil)
	if err != nil {
		return err
	}
	dg, err := c.digest(http.MethodGet, path, "")
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/xml")
	req.Header.Set("Accept-Language", "en-US,*")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("X-ADP-Request-Digest", dg)
	req.Header.Set("X-ADP-Authentication-Token", c.cred.ADPToken)

	_, err = send(c.http, req)
	return err
}

func (c *Client) upload(ctx context.Context, url string, doc Document) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, doc.Content)
	if err != nil {
		return err
	}
	req.ContentLength = doc.Size
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Accept-Language", "en-US,*")
	if _, err := send(c.http, req); err != nil {
		return fmt.Errorf("stk: uploading document: %w", err)
	}
	return nil
}

// clientInfoPayload is the desktop-client fingerprint sent with every signed request.
// Legacy wraps it as ClientInfo; Kindle Docs wraps it as clientInfo.
type clientInfoPayload struct {
	AppName        string `json:"appName"`
	AppVersion     string `json:"appVersion"`
	OS             string `json:"os"`
	OSArchitecture string `json:"osArchitecture"`
}

// call posts a signed JSON request to the selected endpoint.
//
// The body is marshalled once with four-space indentation to match the reference client.
// Those exact bytes are both signed and sent: re-marshalling between the two would
// invalidate the digest. The signer receives req.path, which is the URL request target
// and therefore includes any query string.
func (c *Client) call(ctx context.Context, req apiRequest, out any) error {
	payload := make(map[string]any, len(req.body)+1)
	for k, v := range req.body {
		payload[k] = v
	}
	payload[req.clientInfoKey] = clientInfoPayload{
		AppName: appName, AppVersion: appVersion,
		OS: defaultOSVersion, OSArchitecture: "x64",
	}
	data, err := json.MarshalIndent(payload, "", "    ")
	if err != nil {
		return err
	}
	dg, err := c.digest(http.MethodPost, req.path, string(data))
	if err != nil {
		return err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+req.host+req.path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept-Language", "en-US,*")
	httpReq.Header.Set("User-Agent", "Mozilla/5.0")
	httpReq.Header.Set("X-ADP-Request-Digest", dg)
	httpReq.Header.Set("X-ADP-Authentication-Token", c.cred.ADPToken)

	b, err := send(c.http, httpReq)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("stk: decoding %s response: %w", req.path, err)
	}
	return nil
}

func send(h *http.Client, req *http.Request) ([]byte, error) {
	if h == nil {
		h = http.DefaultClient
	}
	res, err := h.Do(req)
	if err != nil {
		return nil, fmt.Errorf("stk: %s %s: %w", req.Method, req.URL.Host, err)
	}
	defer res.Body.Close()

	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("stk: reading response: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return nil, &APIError{
			Status: res.StatusCode, Host: req.URL.Host,
			Path: req.URL.Path, Body: truncate(b),
		}
	}
	return b, nil
}

func truncate(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}
