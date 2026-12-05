package sendtokindle

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// ---------------------------------------------------------------- mock transport

// recordedRequest is what a mock server saw after the production URL was rewritten to
// the local listener. host is the Host header the library set, not the listener address.
type recordedRequest struct {
	method        string
	host          string
	uri           string
	header        http.Header
	body          []byte
	contentLength int64
}

type routeFunc func(recordedRequest) (status int, body string)

type mockServer struct {
	*httptest.Server

	mu       sync.Mutex
	requests []recordedRequest
	routes   map[string]routeFunc
}

func newMockServer(t *testing.T) *mockServer {
	t.Helper()
	m := &mockServer{}
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.Server.Close)
	return m
}

func (m *mockServer) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rec := recordedRequest{
		method: r.Method, host: r.Host, uri: r.URL.RequestURI(),
		header: r.Header.Clone(), body: body, contentLength: r.ContentLength,
	}

	m.mu.Lock()
	m.requests = append(m.requests, rec)
	routes := m.routes
	m.mu.Unlock()

	route, ok := routes[r.Method+" "+r.URL.Path]
	if !ok {
		http.Error(w, "unexpected request: "+r.Method+" "+r.URL.RequestURI(), http.StatusNotFound)
		return
	}
	status, resp := route(rec)
	if resp != "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, resp)
}

func (m *mockServer) recorded() []recordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]recordedRequest(nil), m.requests...)
}

func okJSON(t *testing.T, v any) routeFunc {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return func(recordedRequest) (int, string) { return http.StatusOK, string(b) }
}

// rewriteTransport sends requests for the production hosts to a local httptest server
// while keeping the original Host header, so tests assert the real host and path rather
// than a test-only base URL. No request leaves the machine.
type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	r.URL.Scheme = t.target.Scheme
	r.URL.Host = t.target.Host
	r.Host = host

	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}

func newMockClient(t *testing.T, m *mockServer, e Endpoint) *Client {
	t.Helper()
	c := testClient(t)
	adapter, err := adapterFor(e)
	if err != nil {
		t.Fatal(err)
	}
	c.endpoint = adapter
	target, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.http = &http.Client{Transport: rewriteTransport{target: target, base: http.DefaultTransport}}
	return c
}

// ---------------------------------------------------------------- assertions

func assertAPIHeaders(t *testing.T, rec recordedRequest) {
	t.Helper()
	for k, want := range map[string]string{
		"Accept":          "application/json",
		"Content-Type":    "application/json",
		"Accept-Language": "en-US,*",
		"User-Agent":      "Mozilla/5.0",
	} {
		if got := rec.header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

// verifySigned recomputes the digest from the request exactly as the server received it:
// method, request target (including query string), date, raw body bytes and ADP token.
// A re-marshalled body or a path without its query would fail here.
func verifySigned(t *testing.T, c *Client, rec recordedRequest) {
	t.Helper()
	if got := rec.header.Get("X-ADP-Authentication-Token"); got != c.cred.ADPToken {
		t.Errorf("X-ADP-Authentication-Token = %q, want %q", got, c.cred.ADPToken)
	}
	dg := rec.header.Get("X-ADP-Request-Digest")
	if dg == "" {
		t.Fatal("missing X-ADP-Request-Digest")
	}
	sigB64, date, ok := strings.Cut(dg, ":")
	if !ok {
		t.Fatalf("X-ADP-Request-Digest has no date suffix: %q", dg)
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		t.Fatalf("X-ADP-Request-Digest is not base64: %v", err)
	}
	sum := sha256.Sum256([]byte(strings.Join(
		[]string{rec.method, rec.uri, date, string(rec.body), c.cred.ADPToken}, "\n")))
	if err := rsa.VerifyPKCS1v15(&c.key.PublicKey, crypto.Hash(0), sum[:], sig); err != nil {
		t.Errorf("signature does not cover %s %s and the exact body received: %v",
			rec.method, rec.uri, err)
	}
}

func decodeBody(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("body is not JSON: %v\n%s", err, b)
	}
	return m
}

func assertKey(t *testing.T, m map[string]any, key string) any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("body has no %q key: %v", key, m)
	}
	return v
}

func assertNoKey(t *testing.T, m map[string]any, key string) {
	t.Helper()
	if v, ok := m[key]; ok {
		t.Errorf("body unexpectedly has %q = %v", key, v)
	}
}

func assertMap(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := assertKey(t, m, key).(map[string]any)
	if !ok {
		t.Fatalf("%q is not a JSON object: %T", key, m[key])
	}
	return v
}

func stringValues(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func assertClientInfo(t *testing.T, body map[string]any, key string) {
	t.Helper()
	info := assertMap(t, body, key)
	if got := info["appName"]; got != appName {
		t.Errorf("%s.appName = %v, want %q", key, got, appName)
	}
	if got := info["os"]; got != defaultOSVersion {
		t.Errorf("%s.os = %v, want %q", key, got, defaultOSVersion)
	}
}

// ---------------------------------------------------------------- adapter tests

func TestLegacyAdapterWireFormat(t *testing.T) {
	m := newMockServer(t)
	m.routes = map[string]routeFunc{
		"POST /GetListOfOwnedDevices": okJSON(t, map[string]any{
			"ownedDevices": []map[string]any{{
				"deviceName":         "Kindle Paperwhite",
				"deviceSerialNumber": "SER-1",
				"deviceCapabilities": map[string]bool{"PDF_CONTENT_ENABLED": true},
			}},
			"statusCode": 0,
		}),
		"POST /GetUploadUrl": okJSON(t, map[string]any{
			"uploadUrl":  m.URL + "/upload/legacy?X-Amz-Signature=fixture",
			"stkToken":   "STK-LEGACY",
			"statusCode": 0,
		}),
		"PUT /upload/legacy": func(recordedRequest) (int, string) { return http.StatusOK, "" },
		"POST /SendToKindle": okJSON(t, map[string]any{"sku": "SKU-LEGACY", "statusCode": 0}),
	}

	c := newMockClient(t, m, EndpointLegacy)
	ctx := context.Background()

	devices, err := c.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "Kindle Paperwhite" ||
		devices[0].Serial != "SER-1" || !devices[0].Capabilities["PDF_CONTENT_ENABLED"] {
		t.Fatalf("unexpected devices: %+v", devices)
	}

	recs := m.recorded()
	if len(recs) != 1 {
		t.Fatalf("Devices made %d requests, want 1", len(recs))
	}
	rec := recs[0]
	if rec.method != http.MethodPost || rec.host != legacyHost || rec.uri != "/GetListOfOwnedDevices" {
		t.Errorf("device list request = %s %s%s, want POST %s/GetListOfOwnedDevices",
			rec.method, rec.host, rec.uri, legacyHost)
	}
	assertAPIHeaders(t, rec)
	verifySigned(t, c, rec)
	body := decodeBody(t, rec.body)
	assertClientInfo(t, body, "ClientInfo")
	assertNoKey(t, body, "clientInfo")

	const content = "legacy-bytes"
	doc := Document{
		Content: strings.NewReader(content), Size: int64(len(content)),
		Title: "Le Comte", Author: "Alexandre Dumas", Format: "EPUB",
		Targets: []string{"SER-1", "SER-2"}, NoArchive: true,
		ForceConvert: true, // legacy must ignore this
	}
	sku, err := c.Send(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sku != "SKU-LEGACY" {
		t.Errorf("sku = %q, want SKU-LEGACY", sku)
	}

	recs = m.recorded()
	if len(recs) != 4 {
		t.Fatalf("Devices+Send made %d requests, want 4", len(recs))
	}

	up := recs[1]
	if up.method != http.MethodPost || up.host != legacyHost || up.uri != "/GetUploadUrl" {
		t.Errorf("upload-url request = %s %s%s, want POST %s/GetUploadUrl",
			up.method, up.host, up.uri, legacyHost)
	}
	assertAPIHeaders(t, up)
	verifySigned(t, c, up)
	upBody := decodeBody(t, up.body)
	assertClientInfo(t, upBody, "ClientInfo")
	if got := upBody["fileSize"]; got != float64(doc.Size) {
		t.Errorf("upload fileSize = %v, want %d", got, doc.Size)
	}

	put := recs[2]
	target, _ := url.Parse(m.URL)
	if put.method != http.MethodPut || put.host != target.Host {
		t.Errorf("upload request = %s %s, want PUT %s", put.method, put.host, target.Host)
	}
	if put.uri != "/upload/legacy?X-Amz-Signature=fixture" {
		t.Errorf("upload request target = %q, want the presigned query string intact", put.uri)
	}
	if string(put.body) != content {
		t.Errorf("uploaded body = %q, want %q", put.body, content)
	}
	if put.contentLength != doc.Size {
		t.Errorf("upload Content-Length = %d, want %d", put.contentLength, doc.Size)
	}
	if got := put.header.Get("User-Agent"); got != "Mozilla/5.0" {
		t.Errorf("upload User-Agent = %q, want Mozilla/5.0", got)
	}
	if got := put.header.Get("Accept-Language"); got != "en-US,*" {
		t.Errorf("upload Accept-Language = %q, want en-US,*", got)
	}
	if got := put.header.Get("X-ADP-Request-Digest"); got != "" {
		t.Errorf("presigned upload must not carry X-ADP-Request-Digest, got %q", got)
	}

	send := recs[3]
	if send.method != http.MethodPost || send.host != legacyHost || send.uri != "/SendToKindle" {
		t.Errorf("send request = %s %s%s, want POST %s/SendToKindle",
			send.method, send.host, send.uri, legacyHost)
	}
	assertAPIHeaders(t, send)
	verifySigned(t, c, send)

	sb := decodeBody(t, send.body)
	meta := assertMap(t, sb, "DocumentMetadata")
	if meta["author"] != "Alexandre Dumas" || meta["inputFormat"] != "EPUB" ||
		meta["title"] != "Le Comte" || meta["crc32"] != float64(0) {
		t.Errorf("legacy DocumentMetadata = %v", meta)
	}
	if got := sb["archive"]; got != false {
		t.Errorf("archive = %v, want false for NoArchive", got)
	}
	if got := sb["deliveryMechanism"]; got != "WIFI" {
		t.Errorf("deliveryMechanism = %v, want WIFI", got)
	}
	if got := sb["outputFormat"]; got != "MOBI" {
		t.Errorf("outputFormat = %v, want MOBI", got)
	}
	if got := sb["stkToken"]; got != "STK-LEGACY" {
		t.Errorf("stkToken = %v, want STK-LEGACY", got)
	}
	if got := strings.Join(stringValues(sb["targetDevices"]), ","); got != "SER-1,SER-2" {
		t.Errorf("targetDevices = %v, want SER-1,SER-2", got)
	}
	for _, key := range []string{
		"clientInfo", "documentMetadata", "fileSize", "forceConvert",
		"sendTimeMillis", "shouldExtractWebContent",
	} {
		assertNoKey(t, sb, key)
	}
}

func TestKindleDocsAdapterWireFormat(t *testing.T) {
	m := newMockServer(t)
	m.routes = map[string]routeFunc{
		"POST /import/kindle-doc/get-device-list": okJSON(t, map[string]any{
			"ownedDevices": []map[string]any{{
				"deviceName":         "Kindle Scribe",
				"deviceSerialNumber": "SER-DOCS",
				"deviceCapabilities": map[string]bool{"PDF_CONTENT_ENABLED": true},
			}},
			"statusCode": 0,
		}),
		"POST /import/upload-url": okJSON(t, map[string]any{
			"uploadUrl":  m.URL + "/upload/docs?X-Amz-Signature=fixture",
			"stkToken":   "STK-DOCS",
			"statusCode": 0,
		}),
		"PUT /upload/docs": func(recordedRequest) (int, string) { return http.StatusOK, "" },
		"POST /import/kindle-doc/send-to-kindle": okJSON(t, map[string]any{
			"sku": "SKU-DOCS", "statusCode": 0,
		}),
	}

	c := newMockClient(t, m, EndpointKindleDocs)
	ctx := context.Background()

	devices, err := c.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "Kindle Scribe" ||
		devices[0].Serial != "SER-DOCS" || !devices[0].Capabilities["PDF_CONTENT_ENABLED"] {
		t.Fatalf("unexpected devices: %+v", devices)
	}

	recs := m.recorded()
	if len(recs) != 1 {
		t.Fatalf("Devices made %d requests, want 1", len(recs))
	}
	rec := recs[0]
	if rec.method != http.MethodPost || rec.host != kindleDocsHost ||
		rec.uri != "/import/kindle-doc/get-device-list" {
		t.Errorf("device list request = %s %s%s, want POST %s/import/kindle-doc/get-device-list",
			rec.method, rec.host, rec.uri, kindleDocsHost)
	}
	assertAPIHeaders(t, rec)
	verifySigned(t, c, rec)
	body := decodeBody(t, rec.body)
	assertClientInfo(t, body, "clientInfo")
	assertNoKey(t, body, "ClientInfo")

	const content = "docs-bytes!"
	doc := Document{
		Content: strings.NewReader(content), Size: int64(len(content)),
		Title: "Kindle Docs", Author: "Test Author", Format: "PDF",
		Targets: []string{"SER-DOCS"}, ForceConvert: true,
	}
	sku, err := c.Send(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sku != "SKU-DOCS" {
		t.Errorf("sku = %q, want SKU-DOCS", sku)
	}

	recs = m.recorded()
	if len(recs) != 4 {
		t.Fatalf("Devices+Send made %d requests, want 4", len(recs))
	}

	up := recs[1]
	if up.method != http.MethodPost || up.host != kindleDocsHost ||
		up.uri != "/import/upload-url" {
		t.Errorf("upload-url request = %s %s%s, want POST %s/import/upload-url",
			up.method, up.host, up.uri, kindleDocsHost)
	}
	assertAPIHeaders(t, up)
	verifySigned(t, c, up)
	upBody := decodeBody(t, up.body)
	assertClientInfo(t, upBody, "clientInfo")
	if got := upBody["fileSize"]; got != float64(doc.Size) {
		t.Errorf("upload fileSize = %v, want %d", got, doc.Size)
	}

	put := recs[2]
	target, _ := url.Parse(m.URL)
	if put.method != http.MethodPut || put.host != target.Host {
		t.Errorf("upload request = %s %s, want PUT %s", put.method, put.host, target.Host)
	}
	if put.uri != "/upload/docs?X-Amz-Signature=fixture" {
		t.Errorf("upload request target = %q, want the presigned query string intact", put.uri)
	}
	if string(put.body) != content {
		t.Errorf("uploaded body = %q, want %q", put.body, content)
	}
	if put.contentLength != doc.Size {
		t.Errorf("upload Content-Length = %d, want %d", put.contentLength, doc.Size)
	}
	if got := put.header.Get("X-ADP-Request-Digest"); got != "" {
		t.Errorf("presigned upload must not carry X-ADP-Request-Digest, got %q", got)
	}

	send := recs[3]
	if send.method != http.MethodPost || send.host != kindleDocsHost ||
		send.uri != "/import/kindle-doc/send-to-kindle" {
		t.Errorf("send request = %s %s%s, want POST %s/import/kindle-doc/send-to-kindle",
			send.method, send.host, send.uri, kindleDocsHost)
	}
	assertAPIHeaders(t, send)
	verifySigned(t, c, send)

	sb := decodeBody(t, send.body)
	meta := assertMap(t, sb, "documentMetadata")
	if meta["author"] != "Test Author" || meta["inputFormat"] != "PDF" ||
		meta["title"] != "Kindle Docs" || meta["crc32"] != float64(0) {
		t.Errorf("docs documentMetadata = %v", meta)
	}
	if got := sb["archive"]; got != true {
		t.Errorf("archive = %v, want true", got)
	}
	if got := sb["fileSize"]; got != float64(doc.Size) {
		t.Errorf("send fileSize = %v, want %d", got, doc.Size)
	}
	if got := sb["forceConvert"]; got != true {
		t.Errorf("forceConvert = %v, want true", got)
	}
	if got, ok := sb["sendTimeMillis"].(float64); !ok || got <= 0 {
		t.Errorf("sendTimeMillis = %v, want a positive epoch-millisecond number", sb["sendTimeMillis"])
	}
	if got := sb["shouldExtractWebContent"]; got != false {
		t.Errorf("shouldExtractWebContent = %v, want false", got)
	}
	if got := sb["stkToken"]; got != "STK-DOCS" {
		t.Errorf("stkToken = %v, want STK-DOCS", got)
	}
	if got := strings.Join(stringValues(sb["targetDevices"]), ","); got != "SER-DOCS" {
		t.Errorf("targetDevices = %v, want SER-DOCS", got)
	}
	for _, key := range []string{
		"ClientInfo", "DocumentMetadata", "deliveryMechanism", "outputFormat",
	} {
		assertNoKey(t, sb, key)
	}
}

// TestCallSignsPathWithQuery proves the digest input is the request target, not just the
// URL path. A signer that drops "?..." produces a different, invalid signature.
func TestCallSignsPathWithQuery(t *testing.T) {
	m := newMockServer(t)
	m.routes = map[string]routeFunc{
		"POST /GetUploadUrl": okJSON(t, map[string]any{"ok": true}),
	}
	c := newMockClient(t, m, EndpointLegacy)

	const path = "/GetUploadUrl?contentDeleted=false&x=1"
	var out map[string]any
	err := c.call(context.Background(), apiRequest{
		host: legacyHost, path: path,
		body:          map[string]any{"fileSize": 7},
		clientInfoKey: "ClientInfo",
	}, &out)
	if err != nil {
		t.Fatal(err)
	}

	recs := m.recorded()
	if len(recs) != 1 {
		t.Fatalf("call made %d requests, want 1", len(recs))
	}
	if got := recs[0].uri; got != path {
		t.Fatalf("request target = %q, want %q", got, path)
	}
	verifySigned(t, c, recs[0])
}

func TestDeregisterSignsPathWithQuery(t *testing.T) {
	m := newMockServer(t)
	m.routes = map[string]routeFunc{
		"GET /FirsProxy/disownFiona": func(recordedRequest) (int, string) { return http.StatusOK, "" },
	}
	c := newMockClient(t, m, EndpointLegacy)

	if err := c.Deregister(context.Background()); err != nil {
		t.Fatal(err)
	}
	recs := m.recorded()
	if len(recs) != 1 {
		t.Fatalf("Deregister made %d requests, want 1", len(recs))
	}
	rec := recs[0]
	if rec.method != http.MethodGet || rec.host != firsHost ||
		rec.uri != "/FirsProxy/disownFiona?contentDeleted=false" {
		t.Errorf("deregister request = %s %s%s", rec.method, rec.host, rec.uri)
	}
	if got := rec.header.Get("Content-Type"); got != "text/xml" {
		t.Errorf("Content-Type = %q, want text/xml", got)
	}
	verifySigned(t, c, rec)
}

// ---------------------------------------------------------------- selection and storage

func TestRegisterRejectsUnknownEndpointBeforeNetwork(t *testing.T) {
	_, err := Register(context.Background(), "code", "verifier", WithEndpoint(Endpoint("bogus")))
	if err == nil {
		t.Fatal("Register accepted an unknown endpoint")
	}
	if !strings.Contains(err.Error(), "unknown endpoint") {
		t.Errorf("Register error = %v, want unknown endpoint", err)
	}
}

func TestEndpointSelectionAndDefault(t *testing.T) {
	if got := newOptions(nil).endpoint; got != EndpointLegacy {
		t.Errorf("default endpoint = %q, want %q", got, EndpointLegacy)
	}

	c := testClient(t)
	var buf bytes.Buffer
	if err := c.Marshal(&buf); err != nil {
		t.Fatal(err)
	}

	legacy, err := Load(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got := legacy.Endpoint(); got != EndpointLegacy {
		t.Errorf("Load endpoint = %q, want %q", got, EndpointLegacy)
	}

	docs, err := LoadWithOptions(bytes.NewReader(buf.Bytes()), WithKindleDocs())
	if err != nil {
		t.Fatal(err)
	}
	if got := docs.Endpoint(); got != EndpointKindleDocs {
		t.Errorf("LoadWithOptions endpoint = %q, want %q", got, EndpointKindleDocs)
	}

	if _, err := LoadWithOptions(bytes.NewReader(buf.Bytes()),
		WithEndpoint(Endpoint("bogus"))); err == nil {
		t.Error("want error for an unknown endpoint")
	}
}

type memoryStore struct {
	data []byte
	err  error
}

func (s *memoryStore) LoadCredential() ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.data == nil {
		return nil, errors.New("no credential")
	}
	return append([]byte(nil), s.data...), nil
}

func (s *memoryStore) SaveCredential(data []byte) error {
	if s.err != nil {
		return s.err
	}
	s.data = append([]byte(nil), data...)
	return nil
}

func TestCredentialStoreRoundTrip(t *testing.T) {
	c := testClient(t)
	var store memoryStore
	if err := c.SaveTo(&store); err != nil {
		t.Fatal(err)
	}
	if len(store.data) == 0 {
		t.Fatal("SaveTo wrote no bytes")
	}

	got, err := LoadFrom(&store, WithKindleDocs())
	if err != nil {
		t.Fatal(err)
	}
	if !got.key.Equal(c.key) {
		t.Error("round trip lost the private key")
	}
	if got.Serial() != c.Serial() || got.Endpoint() != EndpointKindleDocs {
		t.Errorf("round trip lost identity or endpoint: serial=%q endpoint=%q",
			got.Serial(), got.Endpoint())
	}

	if err := c.SaveTo(nil); err == nil {
		t.Error("SaveTo(nil) should fail")
	}
	if _, err := LoadFrom(nil); err == nil {
		t.Error("LoadFrom(nil) should fail")
	}
}
