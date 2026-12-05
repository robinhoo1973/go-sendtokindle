// Package sendtokindle is an unofficial Go client for Amazon's Send to Kindle service.
//
// Amazon publishes no API for this. The protocol is reverse-engineered from the Send to
// Kindle desktop application, following the prior work of stkclient
// (https://github.com/maxdjohnson/stkclient, MIT, © 2022 Max Johnson). It is unofficial
// and unaffiliated with Amazon, and Amazon may change or break it without notice.
//
// Usage is two phases. Registration is interactive and happens once:
//
//	verifier, _ := sendtokindle.NewVerifier()
//	fmt.Println(sendtokindle.SignInURL(verifier)) // open in a browser, sign in
//	code, _ := sendtokindle.AuthorizationCode(redirectURL)
//	client, _ := sendtokindle.Register(ctx, code, verifier)
//	client.Marshal(f) // persist; it is a long-lived credential
//
// Delivery then needs no browser:
//
//	client, _ := sendtokindle.Load(f)
//	devices, _ := client.Devices(ctx)
//	client.Send(ctx, sendtokindle.Document{...})
//
// The package performs no file I/O and reads no configuration: credentials are
// serialised to an io.Writer and knobs are functional options, so callers choose their
// own storage and config format. See docs/adr/0002-no-file-io-in-the-library.md.
package sendtokindle

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// Protocol identity. These are what make Amazon treat the caller as the Send to Kindle
// application; changing any of them breaks authentication. Not configurable.
const (
	clientID    = "658490dfb190e494030082836775981fa23be0c2425441860352ba0f55915b43002d"
	deviceType  = "A1K6D1WRW0MALS"
	productID   = "D21NN3GG"
	appName     = "ShellExtension"
	appVersion  = "1.1.1.253"
	softwareVer = "253"

	// defaultOSVersion is the reference client's value, not the host's. It is part of the
	// fingerprint Amazon is known to accept; WithOSVersion overrides it.
	defaultOSVersion = "MacOSX_10.14.6_x64"
)

// Endpoints. Authentication is centralised on amazon.com whatever the account's
// marketplace — see docs/adr/0004-authenticate-on-amazon-com-for-every-region.md.
const (
	signInHost = "www.amazon.com"
	returnTo   = "https://www.amazon.com/gp/sendtokindle"
	assoc      = "amzn_device_na"
	tokenHost  = "api.amazon.com"
	firsHost   = "firs-ta-g7g.amazon.com"
	stkHost    = "stkservice.amazon.com"
)

// ErrNoAuthorizationCode is returned when a redirect URL carries no authorization code,
// which means the sign-in did not complete.
var ErrNoAuthorizationCode = errors.New("stk: no authorization code in redirect URL")

// Client sends documents to the Kindle devices of one Amazon account.
//
// It holds the Device Credential produced by Register: an ADP token and an RSA private
// key. That credential can push documents to the account's Kindles and deregister itself.
// It cannot read anything, send mail, or reach the account's purchases.
type Client struct {
	cred credential
	key  *rsa.PrivateKey
	http *http.Client
}

// credential is the serialised form of a registered device.
type credential struct {
	Version     int    `json:"version"`
	PrivateKey  string `json:"device_private_key"`
	ADPToken    string `json:"adp_token"`
	Serial      string `json:"device_serial_number"`
	DeviceName  string `json:"device_name"`
	AccountName string `json:"account_name,omitempty"`
	HomeRegion  string `json:"home_region,omitempty"`
}

// OwnedDevice is a Kindle device or reading app registered to the account.
type OwnedDevice struct {
	Name   string `json:"deviceName"`
	Serial string `json:"deviceSerialNumber"`

	// Capabilities is Amazon's raw capability map, e.g. PDF_CONTENT_ENABLED.
	Capabilities map[string]bool `json:"deviceCapabilities"`
}

// Document is one file to deliver.
type Document struct {
	// Content is read exactly once, and Size bytes must be available: the upload is
	// streamed with an explicit Content-Length.
	Content io.Reader
	Size    int64

	Title  string // shown in the Kindle library
	Author string // shown beneath the title
	Format string // input format, e.g. "EPUB"

	// NoArchive delivers to the devices without keeping a copy in the account's cloud
	// library. Documents then never appear in Manage Your Content & Devices, and deleting
	// one from a device deletes it for good — worth setting when the real archive lives
	// somewhere else. The zero value archives, which is what Amazon's own client does.
	NoArchive bool

	// Targets are the serial numbers of the devices to deliver to. Empty means every
	// device returned by Devices, which includes phone and desktop reading apps.
	Targets []string
}

// options carries the installation identity chosen at registration time.
type options struct {
	deviceName string
	serial     string
	osVersion  string
	http       *http.Client
}

// An Option customises registration.
type Option func(*options)

// WithDeviceName sets the device_model reported to Amazon. Defaults to the host's
// hostname. Note Amazon derives the name it displays in Manage Your Content & Devices
// from the application, not from this value.
func WithDeviceName(name string) Option {
	return func(o *options) { o.deviceName = name }
}

// WithSerial pins the device serial number. By default a random one is generated per
// registration; do not share a serial between installations. See
// docs/adr/0001-per-installation-device-identity.md.
func WithSerial(serial string) Option {
	return func(o *options) { o.serial = serial }
}

// WithOSVersion overrides the reported OS string. The default is the reference client's
// value, which Amazon is known to accept; reporting a real modern OS is untested.
func WithOSVersion(v string) Option {
	return func(o *options) { o.osVersion = v }
}

// WithHTTPClient sets the HTTP client used for every request.
func WithHTTPClient(c *http.Client) Option {
	return func(o *options) { o.http = c }
}

func newOptions(opts []Option) *options {
	o := &options{osVersion: defaultOSVersion, http: http.DefaultClient}
	for _, f := range opts {
		f(o)
	}
	if o.serial == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			panic(fmt.Sprintf("stk: reading random bytes: %v", err))
		}
		o.serial = strings.ToUpper(hex.EncodeToString(b))
	}
	if o.deviceName == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			o.deviceName = h
		} else {
			o.deviceName = "stk"
		}
	}
	return o
}

// NewVerifier returns a PKCE code verifier. Pass the same value to SignInURL and Register.
func NewVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("stk: generating verifier: %w", err)
	}
	return b64url(b), nil
}

// SignInURL returns the Amazon sign-in URL to open in a browser. After signing in the
// browser lands on a URL carrying an authorization code; pass it to AuthorizationCode.
func SignInURL(verifier string) string {
	c := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"openid.claimed_id":                {"http://specs.openid.net/auth/2.0/identifier_select"},
		"openid.identity":                  {"http://specs.openid.net/auth/2.0/identifier_select"},
		"openid.ns":                        {"http://specs.openid.net/auth/2.0"},
		"openid.ns.oa2":                    {"http://www.amazon.com/ap/ext/oauth/2"},
		"openid.ns.pape":                   {"http://specs.openid.net/extensions/pape/1.0"},
		"openid.mode":                      {"checkid_setup"},
		"openid.oa2.client_id":             {"device:" + clientID},
		"openid.oa2.scope":                 {"device_auth_access"},
		"openid.oa2.response_type":         {"code"},
		"openid.oa2.code_challenge":        {b64url(c[:])},
		"openid.oa2.code_challenge_method": {"S256"},
		"openid.return_to":                 {returnTo},
		"openid.pape.max_auth_age":         {"0"},
		"openid.assoc_handle":              {assoc},
		"accountStatusPolicy":              {"P1"},
		"pageId":                           {"amzn_device_common_dark"},
		"disableLoginPrepopulate":          {"1"},
	}
	return "https://" + signInHost + "/ap/signin?" + q.Encode()
}

// AuthorizationCode extracts the authorization code from the URL the browser landed on
// after sign-in. It returns ErrNoAuthorizationCode if the sign-in did not complete.
func AuthorizationCode(redirectURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(redirectURL))
	if err != nil {
		return "", fmt.Errorf("stk: parsing redirect URL: %w", err)
	}
	code := u.Query().Get("openid.oa2.authorization_code")
	if code == "" {
		return "", ErrNoAuthorizationCode
	}
	return code, nil
}

// Register exchanges an authorization code for a long-lived Device Credential, creating a
// new device on the account. It is interactive by nature — obtaining code requires a
// browser — so callers should persist the result with Marshal rather than repeat it.
func Register(ctx context.Context, code, verifier string, opts ...Option) (*Client, error) {
	o := newOptions(opts)

	token, err := exchangeToken(ctx, o, code, verifier)
	if err != nil {
		return nil, err
	}
	cred, err := registerDevice(ctx, o, token)
	if err != nil {
		return nil, err
	}
	return newClient(cred, o.http)
}

// Load reads a Device Credential previously written by Marshal.
func Load(r io.Reader) (*Client, error) {
	var c credential
	if err := json.NewDecoder(r).Decode(&c); err != nil {
		return nil, fmt.Errorf("stk: decoding credential: %w", err)
	}
	if c.Version != 1 {
		return nil, fmt.Errorf("stk: unsupported credential version %d", c.Version)
	}
	return newClient(c, http.DefaultClient)
}

// Marshal writes the Device Credential as JSON. It is a secret: store it accordingly.
func (c *Client) Marshal(w io.Writer) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	if err := e.Encode(c.cred); err != nil {
		return fmt.Errorf("stk: encoding credential: %w", err)
	}
	return nil
}

// Serial returns this installation's device serial number.
func (c *Client) Serial() string { return c.cred.Serial }

// HomeRegion returns the marketplace grouping Amazon assigned to the account, such as
// "NA" or "EU". Derived by Amazon at registration, not chosen by the client.
func (c *Client) HomeRegion() string { return c.cred.HomeRegion }

// AccountName returns the account holder's name as Amazon reported it at registration.
func (c *Client) AccountName() string { return c.cred.AccountName }

// SetHTTPClient sets the HTTP client used for subsequent requests.
func (c *Client) SetHTTPClient(h *http.Client) { c.http = h }

func newClient(cred credential, h *http.Client) (*Client, error) {
	blk, _ := pem.Decode([]byte(cred.PrivateKey))
	if blk == nil {
		return nil, errors.New("stk: device private key is not PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("stk: parsing device private key: %w", err)
	}
	if h == nil {
		h = http.DefaultClient
	}
	return &Client{cred: cred, key: key, http: h}, nil
}

func b64url(b []byte) string {
	return strings.TrimRight(base64.URLEncoding.EncodeToString(b), "=")
}
