# The library performs no file I/O and parses no configuration

Knobs (device name, serial, region, HTTP client) are exposed as functional options, and the
Device Credential is serialised to an `io.Writer` / read from an `io.Reader` rather than
written to a path the library chooses. Configuration file handling lives in `cmd/sendtokindle`, the
reference CLI shipped in this repo, not in the package.

## Consequences

Consumers pick their own configuration format and their own storage — a file, a keychain, a
secrets manager, or a test fixture — and the package's dependency footprint stays at the
standard library. The cost is that every consumer must write the few lines that decide where
the Device Credential lives; `cmd/sendtokindle` exists partly to show what those lines look like.

This was a deliberate reversal of the original plan to have the package read a `config.toml`
directly. Doing so would have forced a TOML dependency and a config-discovery policy on
every consumer, to save the author a few lines in one application.
