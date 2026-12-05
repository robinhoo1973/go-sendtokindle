# go-sendtokindle

An **unofficial** Go client for Amazon's Send to Kindle service.

This repository is a fork of [`cyrgim/stk`](https://github.com/cyrgim/stk), which is a Go
port of [`stkclient`](https://github.com/maxdjohnson/stkclient). It is maintained for
InkBridge and other personal tools. It is **not affiliated with, endorsed by, or supported
by Amazon**.

> [!WARNING]
> Amazon publishes no API for Send to Kindle. This package speaks the protocol used by
> Amazon's own desktop application, derived by reverse engineering. Amazon can change or
> break it without notice. Using it means presenting yourself to Amazon as that
> application, and may conflict with Amazon's terms of service. Use it only on an account
> you own, at your own risk. This is not legal advice.

## Status

- Experimental. The protocol is undocumented and may change at any time.
- The upstream code currently targets the legacy `stkservice.amazon.com` send flow.
  Amazon's newer Kindle Docs flow (`kd.amazon.com`, `/import/...`) is not yet implemented.
- No semantic-version stability guarantee until the endpoint generation is verified.
- No credentials, tokens, or account test data are included in this repository.

## Install

```sh
go get github.com/robinhoo1973/go-sendtokindle
```

CLI:

```sh
go install github.com/robinhoo1973/go-sendtokindle/cmd/sendtokindle@latest
```

## Usage

Registration is interactive and happens once. Amazon authenticates a human, so a browser
is required:

```go
verifier, _ := sendtokindle.NewVerifier()
fmt.Println(sendtokindle.SignInURL(verifier)) // open it, sign in

code, _ := sendtokindle.AuthorizationCode(urlYourBrowserEndedUpOn)
client, _ := sendtokindle.Register(ctx, code, verifier)

f, _ := os.OpenFile("credential.json", os.O_WRONLY|os.O_CREATE, 0o600)
client.Marshal(f) // this is a long-lived secret
```

After that, delivery needs no browser:

```go
cred, _ := os.Open("credential.json")
client, _ := sendtokindle.Load(cred)

book, _ := os.Open("book.epub")
info, _ := book.Stat()

sku, err := client.Send(ctx, sendtokindle.Document{
    Content: book,
    Size:    info.Size(),
    Title:   "Book title",
    Author:  "Author",
    Format:  "EPUB",
})
```

Complete examples are in [`example_test.go`](./example_test.go).

CLI:

```sh
sendtokindle auth
# open the printed URL, sign in, then paste the final address-bar URL:
sendtokindle auth 'https://www.amazon.com/gp/sendtokindle?...authorization_code=...'
sendtokindle devices
sendtokindle send book.epub --target 'My Kindle'
sendtokindle deregister
```

## Credential

The credential is an ADP token plus an RSA private key. Anyone holding it can push
documents to the account's Kindles and deregister the synthetic device. It cannot read
purchases, notes, or email.

- Store it owner-readable (`0600`) or in an OS keychain. The library performs no file I/O;
  storage is the caller's responsibility.
- Do not log it, commit it, or send it to any third party.
- `deregister` removes the synthetic device from Amazon; deleting the local file alone does
  not revoke it.

## Protocol notes

- Authentication is always through `amazon.com`; Amazon derives the account's home region.
- Device serials are generated per installation and persisted. Do not regenerate on every
  launch.
- Request signing is PKCS#1 v1.5 over a **bare** SHA-256 digest, with no ASN.1 DigestInfo
  prefix. In Go this is `rsa.SignPKCS1v15(nil, key, crypto.Hash(0), digest)`.
- The library has no retry-on-auth-failure behavior, no CAPTCHA/2FA bypass, and no bulk
  sending.

## Differences from upstream

This fork currently:

- renames the module, package, command, and credential path for InkBridge;
- keeps the upstream MIT attribution and warning;
- is prepared for an endpoint adapter (legacy vs Kindle Docs) in a follow-up change.

It does not yet implement the newer Kindle Docs endpoints. Verify against a test account
before relying on it.

## Licence

MIT. See [`LICENSE`](./LICENSE). Upstream copyright and attribution are retained.
