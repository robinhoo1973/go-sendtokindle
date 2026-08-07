# The Request Digest signs a bare SHA-256 digest with no DigestInfo prefix

The signature is standard PKCS#1 v1.5 — `00 01 FF×221 00 || digest` — but over a **bare
SHA-256 digest with no ASN.1 DigestInfo prefix**. In Go that is
`rsa.SignPKCS1v15(rand, key, crypto.Hash(0), sum[:])`: passing `crypto.Hash(0)` tells the
standard library to treat the input as the already-prefixed message and only apply padding.

## Consequences

The obvious "correction" — changing `crypto.Hash(0)` to `crypto.SHA256` — **breaks
authentication**, because it prepends the ASN.1 DigestInfo header that Amazon does not
expect. The server rejects it with:

```
HTTP 403  {"Message":"Couldn't decrypt the request's signature using the device
           info's public key: "}
```

Note that error message is generic. It is what you get for *any* signature mismatch, so it
identifies neither the key nor the padding as the cause. Verified working against a live
account on 2026-08-06.

## History

An earlier revision of this ADR claimed the padding was one byte *shorter* than PKCS#1 v1.5
(`FF×220`) and that `rsa.SignPKCS1v15` therefore could not be used. That was wrong: it came
from miscounting a copy-pasted hex literal by one byte. The reference implementation
hand-rolls the padding with big integers, which makes it look exotic, but the bytes it
produces are ordinary PKCS#1 v1.5. Counting the `FF` run in the *installed* source rather
than in a transcription is what settled it — a reminder that with a protocol this
undocumented, the source of truth must be the artefact itself.
