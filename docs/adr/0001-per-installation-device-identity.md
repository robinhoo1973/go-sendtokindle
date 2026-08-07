# Device serial numbers are generated per installation, not shipped as a constant

`stkclient`, the reference implementation this library derives from, hardcodes a single
`device_serial_number` (`ZYSQ37GQ5JQDAIKDZ3WYH6I74MJCVEGG`) and a `device_model` of
`"Maxs MacBook Pro"`, so every user of that library registers the same device fingerprint
with Amazon. We instead generate a random serial at first Registration, persist it in the
Device Credential, and default `device_model` to the machine hostname — both overridable
via options.

## Consequences

A shared serial is the kind of signal that invites account flagging, and it would only get
worse if a second library propagated it at Go's distribution scale. The cost is that a lost
Device Credential means a new serial and therefore a new registered device on the account —
the old one must be deregistered by hand at *Manage Your Content & Devices*.

Note the distinction this draws, which the whole library is organised around: **Protocol
Identity** (client id, device type, pid, app version) stays fixed because it is what makes
Amazon treat us as the Send to Kindle application, while **Installation Identity** (serial,
model) must be unique. Only the latter is exposed.
