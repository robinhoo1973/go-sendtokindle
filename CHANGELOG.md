# Changelog

## Unreleased

### Added

- Endpoint adapter with two protocol generations:
  - `EndpointLegacy` (default): `stkservice.amazon.com`, `/GetListOfOwnedDevices`,
    `/GetUploadUrl`, `/SendToKindle`, PascalCase payloads, `deliveryMechanism: WIFI`,
    `outputFormat: MOBI`.
  - `EndpointKindleDocs`: `kd.amazon.com`, `/import/kindle-doc/get-device-list`,
    `/import/upload-url`, `/import/kindle-doc/send-to-kindle`, camelCase payloads,
    `fileSize`, `forceConvert`, `sendTimeMillis`, `shouldExtractWebContent: false`.
    **Experimental and not live-verified.**
- `WithEndpoint` and `WithKindleDocs` options.
- `LoadWithOptions` so a loaded credential can select Kindle Docs or an HTTP client while
  `Load` keeps its existing legacy behaviour.
- `Client.Endpoint` to report the selected generation.
- `Document.ForceConvert` (Kindle Docs only) and existing `NoArchive`/`Targets` support
  wired into both payloads.
- Optional `CredentialStore`, `Client.SaveTo` and `LoadFrom`; still no file I/O or keychain
  dependency in the library.
- Mock-server tests covering device list, upload URL, presigned PUT and send for both
  adapters, asserting host, path/query, headers, exact body bytes and signature input.
- Negative regression test showing `crypto.SHA256` adds a DigestInfo prefix and is not the
  wire format.
- README notes for endpoint generations, InkBridge usage, and the experimental status of
  Kindle Docs.

### Changed

- Rename module to `github.com/robinhoo1973/go-sendtokindle`.
- Rename package to `sendtokindle` and command to `sendtokindle`.
- Rename default CLI credential path to `sendtokindle/credential.json`.
- Add security notes and fork-specific README.

### Notes

- The legacy endpoint remains the default. Kindle Docs has not been verified against a
  live Amazon account.
- No credentials, tokens, or account data are included.
