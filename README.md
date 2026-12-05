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
- Two delivery protocol generations are supported. The default remains the legacy flow
  for compatibility with existing callers:

  | Endpoint | Host | Delivery paths | Status |
  | --- | --- | --- | --- |
  | `EndpointLegacy` (default) | `stkservice.amazon.com` | `/GetListOfOwnedDevices`, `/GetUploadUrl`, `/SendToKindle` | Existing behaviour; keep for production |
  | `EndpointKindleDocs` | `kd.amazon.com` | `/import/kindle-doc/get-device-list`, `/import/upload-url`, `/import/kindle-doc/send-to-kindle` | **Experimental**; not live-verified by this project |

- The legacy adapter sends PascalCase `ClientInfo` / `DocumentMetadata`, `deliveryMechanism`
  `WIFI` and `outputFormat` `MOBI`.
- The Kindle Docs adapter sends camelCase `clientInfo` / `documentMetadata`, plus
  `fileSize`, `forceConvert`, `sendTimeMillis` and `shouldExtractWebContent: false`; it does
  **not** send `deliveryMechanism` or `outputFormat`.
- `EndpointKindleDocs` is implemented from the public `stkclient` v0.3.0 reference. It has
  **not been verified against a live Amazon account** by this repository, and Amazon can
  change it without notice.
- No semantic-version stability guarantee until the endpoint generation is verified.
- No credentials, tokens, or account test data are included in this repository. The test
  suite uses local mock servers only.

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
client, _ := sendtokindle.Load(cred) // legacy endpoint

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
sendtokindle --target 'My Kindle' send book.epub
sendtokindle deregister

# Experimental Kindle Docs flow (global flags must precede the subcommand):
sendtokindle --endpoint kindle-docs auth '<redirect URL>'
sendtokindle --endpoint kindle-docs devices
sendtokindle --endpoint kindle-docs --target 'My Kindle' send book.epub
```

The CLI defaults to `--endpoint legacy`. The credential does not store the endpoint
generation, so pass the same flag to every command. Kindle Docs remains experimental and
is not live-verified.

### Choosing an endpoint generation

`Load` keeps using the legacy endpoint. Kindle Docs is opt-in:

```go
client, err := sendtokindle.LoadWithOptions(cred, sendtokindle.WithKindleDocs())
```

or select it when registering:

```go
client, err := sendtokindle.Register(ctx, code, verifier,
    sendtokindle.WithEndpoint(sendtokindle.EndpointKindleDocs))
```

`WithKindleDocs()` is shorthand for `WithEndpoint(EndpointKindleDocs)`. Unknown endpoint
values are rejected when the client is created.

> [!WARNING]
> The Kindle Docs endpoint is experimental and **not live-verified** by this project. It
> follows public reverse-engineered references and may fail or change without notice. The
> default remains `EndpointLegacy`. Validate it on a test account before relying on it.

The serialised credential does not record which generation was used. Pass the option on
every `LoadWithOptions` call, or persist the choice in your own configuration.

### Delivery options

`Document` controls targeting and archiving:

```go
doc := sendtokindle.Document{
    Content: f,
    Size:    size,
    Title:   "Book title",
    Author:  "Author",
    Format:  "EPUB",

    // Empty means every device returned by Devices, including reading apps.
    Targets: []string{"G0910L04918507GD"},

    // NoArchive skips the Amazon cloud library; deleting the item from a device
    // is then final. The zero value archives.
    NoArchive: true,

    // Kindle Docs only: convert PDFs to Kindle format instead of preserving
    // their layout. Ignored by the legacy endpoint.
    ForceConvert: false,
}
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

The optional `CredentialStore` interface is a minimal storage-agnostic hook for callers
that do not want to manage an `io.Reader`/`io.Writer` pair themselves:

```go
client, err := sendtokindle.LoadFrom(myStore, sendtokindle.WithKindleDocs())
err = client.SaveTo(myStore)
```

The library supplies no implementation and adds no file or keychain dependency.

## Protocol notes

- Authentication is always through `amazon.com`; Amazon derives the account's home region.
  Endpoint selection affects delivery only, not registration.
- Device serials are generated per installation and persisted. Do not regenerate on every
  launch.
- Request signing is PKCS#1 v1.5 over a **bare** SHA-256 digest, with no ASN.1 DigestInfo
  prefix. In Go this is `rsa.SignPKCS1v15(nil, key, crypto.Hash(0), digest)`.
- The signature covers the method, the URL request target (including any query string), the
  signing date, the exact request body bytes, and the ADP token. The same marshalled body
  bytes are signed and sent; the body is not re-encoded in between.
- Both generations use the same signing scheme and response shapes. They differ in host,
  paths, payload spelling, and the extra Kindle Docs delivery fields.
- The library has no retry-on-auth-failure behavior, no automatic fallback between endpoint
  generations, no CAPTCHA/2FA bypass, and no bulk sending.

## InkBridge notes

InkBridge is the primary consumer of this fork:

- Keep `EndpointLegacy` as the production default until Kindle Docs is verified against a
  real test account. Endpoint choice is explicit; the library does not silently fall back.
- Select Kindle Docs per client with `WithKindleDocs()` rather than storing it in the
  credential; the credential format is unchanged from upstream.
- Credential persistence stays in InkBridge. Use `Marshal`/`Load`, or implement
  `CredentialStore` for the storage layer of your choice.
- The library still performs no file I/O and has no keychain dependency.
- This change is additive: existing legacy calls keep compiling and behave as before.

## Differences from upstream

This fork currently:

- renames the module, package, command, and credential path for InkBridge;
- adds an `Endpoint` adapter for the legacy and Kindle Docs protocol generations;
- keeps the upstream MIT attribution and warning;
- leaves the legacy flow as the default and the Kindle Docs flow experimental.

Verify against a test account before relying on the Kindle Docs flow. The legacy flow's
signing behaviour is covered by regression tests (including the `crypto.Hash(0)` bare-digest
requirement).

## Licence

MIT. See [`LICENSE`](./LICENSE). Upstream copyright and attribution are retained.
