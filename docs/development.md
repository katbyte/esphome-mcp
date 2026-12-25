# Development

```bash
make            # fmt + build
make check-all  # build + unit tests + the live suites (needs docker) + every linter
make generate   # read the dashboard's commands from its source and regenerate sdk/devicebuilder
make proto      # regenerate the device client's messages from ESPHome's api.proto
```

## Tests

`make test` is fast and needs no dashboard.

Everything else runs against **a real ESPHome dashboard in Docker**, because a stub can only confirm what you already believed.

`.scripts/testenv.sh` starts the dashboard at the release the client is built for, with pretend devices beside it. Each is ESPHome's own firmware built to run as a program, so it speaks the real device API:

| device | what it is |
|---|---|
| `desk` | runs, and is sound |
| `porch` | runs, with no API encryption, an OTA with no password, and everything logged |
| `shed` | never comes online; a Wi-Fi password written in, a hotspot and OTA with no password |
| `broken` | a configuration that does not validate |

Nothing it starts is reachable from another machine. The first run builds the pretend devices, which takes a few minutes; later runs reuse them.

| | Covers | Command |
|---|---|---|
| `acceptance/devicebuilder/` | the dashboard's client: every read it has, and jobs and logs as they stream | `make testacc-sdk` |
| `acceptance/esphomeapi/` | the device client, against the pretend devices | `make testacc-sdk` |
| `acceptance/tools/` | every MCP tool, and the built binary over stdio | `make testacc-tools` |

```bash
make testacc        # the live suites, on a throwaway dashboard, torn down after
make cover          # the unit tests and the live suites, merged into one coverage number

eval "$(make testenv-up)"   # or keep a dashboard up and run against it
go test -tags acceptance ./acceptance/...
make testenv-down
```

`docs/tools.md` is written from the tools: `go test ./cli/ -run TestTheToolsPageIsWhatIsRegistered -update` writes it again, and the test fails while it is out of date.

## Releases

See [CONTRIBUTING.md](../CONTRIBUTING.md).
