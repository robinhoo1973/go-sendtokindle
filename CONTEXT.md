# go-sendtokindle

A Go client for Amazon's **Send to Kindle** service. Amazon publishes no API for this;
the protocol is reverse-engineered from the Send to Kindle desktop application, following
the prior work of [`stkclient`](https://github.com/maxdjohnson/stkclient) (MIT, © 2022 Max
Johnson).

## Language

### Identity

**Protocol Identity**:
The fixed values that make Amazon treat a caller as the Send to Kindle application —
OAuth client id, device type, product id, app name and version. Not configurable;
changing any of them breaks authentication.

**Installation Identity**:
The values that distinguish one installation from every other one — device serial number
and device model. Must be unique per installation.
_Avoid_: device info, client config

**Home Region**:
The marketplace grouping Amazon assigns to an account (`NA`, `EU`, …), reported in the
registration response. Derived by Amazon, never chosen by the client — authentication
always goes through amazon.com. See
[ADR-0004](./docs/adr/0004-authenticate-on-amazon-com-for-every-region.md).
_Avoid_: region, marketplace, locale

### Authentication

**Registration**:
The one-time exchange that converts a browser authorization code into a long-lived
Device Credential. Interactive: it cannot be performed headlessly.
_Avoid_: login, sign-in, auth

**Device Credential**:
The ADP token and RSA private key returned by Registration. Long-lived, and the only
secret the client holds. It can push documents to the owner's Kindle and disown itself;
it can do nothing else.
_Avoid_: token, credentials, session

**Request Digest**:
The per-request signature proving possession of the Device Credential. PKCS#1 v1.5 over a
bare SHA-256 of `method \n path \n date \n body \n adp_token`, with no ASN.1 DigestInfo
prefix — see [ADR-0003](./docs/adr/0003-signature-over-bare-digest.md).
_Avoid_: signature, HMAC

### Delivery

**Owned Device**:
A Kindle device or reading app registered to the account, addressable by serial number.
A Send targets one or more of these.

**Send**:
The three-step delivery of one document: request an upload URL, PUT the bytes, then
instruct Amazon to deliver it to named Owned Devices.
_Avoid_: upload, push, transfer

**STK Token**:
The opaque handle Amazon returns with an upload URL, tying the uploaded bytes to a
subsequent Send. Single-use.
