# stk — Amazon Send to Kindle client for Go

Send files to your Kindle from Go. No email, no attachment size limit, no approved-sender
setup.

```go
client, _ := stk.Load(f)

f, _ := os.Open("book.epub")
fi, _ := f.Stat()

sku, err := client.Send(ctx, stk.Document{
    Content: f, Size: fi.Size(),
    Title:   "Le Comte de Monte-Cristo",
    Author:  "Alexandre Dumas",
    Format:  "EPUB",
})
```

> [!WARNING]
> **Unofficial and unaffiliated with Amazon.** Amazon publishes no API for Send to Kindle.
> This package speaks the protocol used by Amazon's own desktop application, derived by
> reverse-engineering. Amazon can change or break it without notice, and using it means
> presenting yourself to Amazon as that application. Use it on an account you own.

## Credits

This is a Go port of **[stkclient](https://github.com/maxdjohnson/stkclient)** by
[Max Johnson](https://github.com/maxdjohnson) (MIT, © 2022), which did the original protocol
work. Without it this package would not exist. His copyright is retained in [LICENSE](./LICENSE).

Two things are done differently here, both deliberate — see [the ADRs](./docs/adr):

- **Device serials are generated per installation.** `stkclient` ships one constant serial,
  so every user of it registers the same fingerprint with Amazon. This package generates a
  random serial at registration and persists it.
- **No file I/O, no configuration parsing.** Credentials serialise to an `io.Writer`;
  storage and config format are the caller's choice. The package depends only on the
  standard library.

## Install

```sh
go get github.com/cyrgim/stk
```

The CLI:

```sh
go install github.com/cyrgim/stk/cmd/stk@latest
```

## Registering

Registration is interactive — it needs a browser once — and produces a long-lived
credential you should persist.

```sh
stk auth                       # prints a sign-in URL
# open it, sign in, then copy the URL the browser ends up on
stk auth 'https://www.amazon.com/gp/sendtokindle?...authorization_code=...'
stk devices
stk send book.epub --target 'My Kindle'
```

In code:

```go
verifier, _ := stk.NewVerifier()
fmt.Println(stk.SignInURL(verifier))   // open in a browser

code, err := stk.AuthorizationCode(redirectURL)
client, err := stk.Register(ctx, code, verifier,
    stk.WithDeviceName("my-mac-mini"),  // default: hostname
)

var buf bytes.Buffer
client.Marshal(&buf)                   // persist buf — it is a secret
```

### What the credential can do

An ADP token plus an RSA private key. Anyone holding it can **push documents to your
Kindles and deregister the device**. It cannot read anything, send mail, or touch your
Amazon purchases. Store it owner-readable; revoke it with `stk deregister`, or from
*Manage Your Content & Devices*.

## Regions

**Authentication always goes through `amazon.com`, whatever marketplace your account
belongs to.** Amazon derives your region and reports it as `HomeRegion()` — `NA`, `EU`, and
so on.

This surprises people, so to save you the experiment: no `amzn_device_*` handle works
against `amazon.fr` or `amazon.de`, no regional service hosts exist
(`stkservice.amazon.co.uk` and friends are NXDOMAIN), and `openid.return_to` must share the
sign-in host's domain. There is nothing regional to configure.

Verified against an `amazon.fr` account (`HomeRegion() == "EU"`) on 2026-08-06.

## Formats

`Document.Format` is the *input* format: `EPUB`, `PDF`, `DOCX`, `DOC`, `RTF`, `TXT`, `HTM`,
`HTML`, `MOBI`, `AZW`, `JPEG`, `PNG`, `GIF`, `BMP`. Amazon converts on its side. EPUB is the
best-supported route for reflowable text.

## Stability

Every constant in this package is an *observation*, not a documented contract. The tests
pin the parts that are easy to break by "fixing" them — notably the request signature,
which is PKCS#1 v1.5 over a **bare** SHA-256 digest with no ASN.1 DigestInfo prefix.
Changing `crypto.Hash(0)` to `crypto.SHA256` makes every request fail with an opaque 403.

## Licence

MIT. See [LICENSE](./LICENSE).
