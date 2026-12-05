package sendtokindle

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net/url"
	"strings"
	"testing"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	c, err := newClient(credential{
		Version: 1, PrivateKey: string(pemBytes), ADPToken: "{enc:test}{serial:Mg==}",
		Serial: "ABC123", HomeRegion: "EU", AccountName: "Test",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDigestPadding is the regression test for the one thing in this package that is easy
// to "fix" into breakage. Amazon expects PKCS#1 v1.5 over a BARE SHA-256 digest; using
// crypto.SHA256 instead of crypto.Hash(0) prepends an ASN.1 DigestInfo header and every
// request then fails with an opaque 403. The reference client hand-rolls the same padding
// with big integers, which is what this reproduces independently.
func TestDigestPadding(t *testing.T) {
	c := testClient(t)

	got, err := c.digest("POST", "/GetListOfOwnedDevices", "BODY")
	if err != nil {
		t.Fatal(err)
	}
	sigB64, date, ok := strings.Cut(got, ":")
	if !ok {
		t.Fatalf("digest header has no date suffix: %q", got)
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		t.Fatalf("signature is not base64: %v", err)
	}
	if len(sig) != 256 {
		t.Errorf("signature length = %d, want 256", len(sig))
	}

	// Recover the encoded message with the public exponent and check its exact shape:
	// 00 01 FF*221 00 || sha256, i.e. no ASN.1 prefix between the 00 and the digest.
	m := new(big.Int).Exp(new(big.Int).SetBytes(sig), big.NewInt(int64(c.key.E)), c.key.N)
	em := make([]byte, 256)
	m.FillBytes(em)

	sum := sha256.Sum256([]byte(strings.Join(
		[]string{"POST", "/GetListOfOwnedDevices", date, "BODY", c.cred.ADPToken}, "\n")))

	want := append([]byte{0x00, 0x01}, bytes.Repeat([]byte{0xff}, 221)...)
	want = append(want, 0x00)
	want = append(want, sum[:]...)

	if !bytes.Equal(em, want) {
		t.Errorf("encoded message mismatch\n got %x…%x\nwant %x…%x", em[:8], em[240:], want[:8], want[240:])
	}
}

func TestDigestCoversDateAndBody(t *testing.T) {
	c := testClient(t)
	a, _ := c.digest("POST", "/p", "one")
	b, _ := c.digest("POST", "/p", "two")
	if a == b {
		t.Error("digest is identical for different bodies")
	}
}

func TestAuthorizationCode(t *testing.T) {
	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{
			name: "typical redirect",
			in:   "https://www.amazon.com/gp/sendtokindle?openid.mode=id_res&openid.oa2.authorization_code=ANVjXpKnlPxODpUuGABhCyOr&serial=",
			want: "ANVjXpKnlPxODpUuGABhCyOr",
		},
		{name: "surrounding whitespace", in: "  https://x/?openid.oa2.authorization_code=AB12  ", want: "AB12"},
		{name: "sign-in not completed", in: "https://www.amazon.com/gp/sendtokindle", wantErr: true},
		{name: "not a url", in: "://nope", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := AuthorizationCode(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got %q, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSignInURLCarriesPKCEChallenge(t *testing.T) {
	const verifier = "test-verifier"
	u, err := url.Parse(SignInURL(verifier))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != signInHost {
		t.Errorf("host = %q, want %q", u.Host, signInHost)
	}
	sum := sha256.Sum256([]byte(verifier))
	if got, want := u.Query().Get("openid.oa2.code_challenge"), b64url(sum[:]); got != want {
		t.Errorf("code_challenge = %q, want %q", got, want)
	}
	if got := u.Query().Get("openid.oa2.code_challenge_method"); got != "S256" {
		t.Errorf("code_challenge_method = %q, want S256", got)
	}
	// return_to must share the sign-in host's domain or Amazon 404s the request.
	if !strings.Contains(u.Query().Get("openid.return_to"), signInHost) {
		t.Errorf("return_to %q is not on %s", u.Query().Get("openid.return_to"), signInHost)
	}
}

func TestCredentialRoundTrip(t *testing.T) {
	c := testClient(t)
	var buf bytes.Buffer
	if err := c.Marshal(&buf); err != nil {
		t.Fatal(err)
	}
	got, err := Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Serial() != c.Serial() || got.HomeRegion() != c.HomeRegion() {
		t.Errorf("round trip lost fields: %+v", got.cred)
	}
	if !got.key.Equal(c.key) {
		t.Error("round trip lost the private key")
	}
}

func TestLoadRejectsUnknownVersion(t *testing.T) {
	if _, err := Load(strings.NewReader(`{"version":99}`)); err == nil {
		t.Error("want error for unsupported version")
	}
}

// Serials must differ per installation: a shared serial is a shared fingerprint with
// every other user of this library. See docs/adr/0001-per-installation-device-identity.md.
func TestDefaultSerialIsRandom(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		s := newOptions(nil).serial
		if len(s) != 32 {
			t.Fatalf("serial %q has length %d, want 32", s, len(s))
		}
		if seen[s] {
			t.Fatalf("duplicate serial generated: %s", s)
		}
		seen[s] = true
	}
}

func TestOptionsOverrideDefaults(t *testing.T) {
	o := newOptions([]Option{
		WithSerial("FIXED"), WithDeviceName("my-mac"), WithOSVersion("Linux_x64"),
	})
	if o.serial != "FIXED" || o.deviceName != "my-mac" || o.osVersion != "Linux_x64" {
		t.Errorf("options not applied: %+v", o)
	}
}

func TestSendValidatesDocument(t *testing.T) {
	c := testClient(t)
	if _, err := c.Send(t.Context(), Document{Format: "EPUB", Size: 0}); err == nil {
		t.Error("want error for zero size")
	}
	if _, err := c.Send(t.Context(), Document{Size: 10}); err == nil {
		t.Error("want error for missing format")
	}
}
