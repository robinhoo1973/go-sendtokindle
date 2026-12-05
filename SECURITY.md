# Security

This is an unofficial client for a reverse-engineered Amazon service. Treat it as
experimental.

## Secrets

The Device Credential contains an ADP token and an RSA private key. It can push documents
to the owner's Kindle devices and deregister the synthetic device.

- Never commit credentials, tokens, private keys, or real account fixtures.
- Store credentials in an OS keychain where possible. The library only serialises to an
  `io.Writer`; file storage is the caller's choice.
- If a file is used, mode `0600` is required. Do not log or transmit it.
- Deleting the local credential does not revoke the device on Amazon. Use `deregister` or
  remove the device in Amazon's Content & Devices page.

## Authentication

- Do not collect or store the Amazon password, OTP, passkey, or CAPTCHA response.
- Registration must be user-driven in a real browser. This package does not automate
  sign-in, 2FA, CAPTCHA, or account recovery.
- Do not add retries that create synthetic devices or bypass rate limits.

## Reporting

Open a private security advisory on GitHub rather than a public issue for credential or
protocol vulnerabilities. Do not include live tokens, account identifiers, or book content
in reports.
