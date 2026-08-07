# Authentication always goes through amazon.com, whatever the account's marketplace

Sign-in, token exchange and device registration all target `www.amazon.com`,
`api.amazon.com` and `firs-ta-g7g.amazon.com` regardless of which Amazon marketplace the
user's account belongs to. The account's region is **derived by Amazon** and returned as
`home_region` in the registration response — it is not something the client selects.

Verified on 2026-08-06 with an amazon.fr account: sign-in at `www.amazon.com` with French
credentials succeeds and registration returns `home_region: EU`. Delivery through
`stkservice.amazon.com` then works normally for that EU device.

## Considered options

The obvious design was a per-marketplace `Region` struct — different sign-in host,
`assoc_handle`, `return_to`, identity host and FIRS host per country. It does not work,
and the evidence is unambiguous:

- Every `amzn_device_*` handle tried against `www.amazon.fr` returns Amazon's generic
  "Looking for Something?" 404: `na`, `eu`, `fr`, `uk`, `common`. Same on `amazon.de`.
- No regional service hosts exist at all — `stkservice.amazon.co.uk`,
  `stkservice-eu.amazon.com`, `firs-ta-g7g.amazon.co.uk` and similar are all NXDOMAIN.
- `openid.return_to` must be on the **same domain as the sign-in host**. Pointing a
  `.com` sign-in at an `.fr` return URL is a hard 404, ruling out any hybrid.

## Consequences

There is no `Region` type and no region option, which removes what looked like this
library's main point of difference from `stkclient`. Users in every marketplace share one
code path — so the NA path is not a separate, untestable branch, and the amazon.fr
verification exercises the same code that a US user runs.

A future reader who notices the US-centric hostnames will be tempted to "add EU support".
The probes above are why that is wasted effort: this flow is centralised, not regional.
