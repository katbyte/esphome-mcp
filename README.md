# esphome-mcp - an ESPHome MCP server, CLI and Go SDK

[![GitHub release](https://img.shields.io/github/v/release/katbyte/esphome-mcp?color=blueviolet)](https://github.com/katbyte/esphome-mcp/releases/latest)
[![Go Version](https://img.shields.io/github/go-mod/go-version/katbyte/esphome-mcp?color=00ADD8)](https://github.com/katbyte/esphome-mcp/blob/main/go.mod)
[![License](https://img.shields.io/github/license/katbyte/esphome-mcp?color=blue)](https://github.com/katbyte/esphome-mcp/blob/main/LICENSE)
![build](https://github.com/katbyte/esphome-mcp/actions/workflows/build.yaml/badge.svg)
![tests](https://github.com/katbyte/esphome-mcp/actions/workflows/pr-acceptance.yaml/badge.svg)
![lint](https://github.com/katbyte/esphome-mcp/actions/workflows/pr-golangci-lint.yaml/badge.svg)
[![coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/katbyte/esphome-mcp/badges/coverage.json)](https://github.com/katbyte/esphome-mcp/actions/workflows/coverage.yaml)

Lets a model look after [ESPHome](https://esphome.io) devices from any [MCP](https://modelcontextprotocol.io) client: read and check their configurations, see what each device is doing, find out why one is offline, and with writes on change a configuration and flash it. It talks to the ESPHome dashboard, and to the devices themselves.

It only reads unless told otherwise. No tool reads, changes or searches `secrets.yaml`.

## Install

Take a binary from [the releases](https://github.com/katbyte/esphome-mcp/releases), run the image `ghcr.io/katbyte/esphome-mcp`, or `go install github.com/katbyte/esphome-mcp@latest`. It is written for ESPHome 2026.11.3, which ships Device Builder 1.28.2.

## Quick start

Reach the dashboard straight, with its username and password when it has them:

```bash
export ESPHOME_SERVER=https://esphome.example.net
export ESPHOME_USERNAME=...
export ESPHOME_PASSWORD=...
esphome-mcp info
```

Or reach the ESPHome app on Home Assistant OS through Home Assistant, with a long-lived access token:

```bash
export ESPHOME_HA_SERVER=https://homeassistant.example.net
export ESPHOME_HA_TOKEN=...
esphome-mcp info
```

Register the server with Claude Code. It only reads unless `--enable-write` is given.

```bash
claude mcp add esphome -e ESPHOME_SERVER=https://esphome.example.net -e ESPHOME_USERNAME=... -e ESPHOME_PASSWORD=... -- esphome-mcp serve
```

## What is here

| | |
|---|---|
| `sdk/devicebuilder` | a typed client with a method for every command the dashboard takes, generated from its source at the pinned release |
| `sdk/devicebuilderws` | the connection it calls through: signs in, reconnects, and follows long jobs and logs as they stream |
| `sdk/esphomeapi` | a client for a device itself, over the API Home Assistant uses: what it is, its entities, their states and its log |
| `sdk/ingress` | finds the ESPHome app behind a Home Assistant and reaches it through the app proxy |
| `sdk/devicebuildertest` | a stand-in dashboard for tests |
| `tools` | the MCP tools, and which of them a session gets |
| `esphome-mcp serve` | the MCP server, over stdio or HTTP |
| `esphome-mcp tools` | lists the tools the flags would load, with no dashboard |
| `esphome-mcp info` | checks an address and a sign-in |

## Toolsets

A session loads `core` and `config` unless `--toolsets` names others, or `all`. It only reads until `--enable-write` is given, and deletes nothing until `--enable-delete` is given as well. Every write takes `dry_run`, and `--undo` keeps a way back. `--ask` has each change wait for your yes at the client. [Tools](docs/tools.md) lists every tool.

| toolset | what it covers |
|---|---|
| `core` | the devices, and reading a configuration |
| `config` | check a configuration, make or change one, build and flash the firmware, and the build jobs |
| `live` | ask a device itself what it is and what it reads, follow its log, and find out why it is offline or crashed |
| `history` | the saved versions of each configuration: read one, see what changed, put one back |
| `manage` | rename, copy, archive, delete and label devices |
| `catalog` | the components and boards ESPHome supports, a search across every configuration, and the dashboard's version |

What Home Assistant knows about ESPHome devices is in [home-assistant-mcp](https://github.com/katbyte/home-assistant-mcp): their state, updates waiting and installing them.

## Settings

| flag | environment | what it is |
|---|---|---|
| `--server` | `ESPHOME_SERVER` | the dashboard's address, as a browser takes it |
| `--username`, `--password` | `ESPHOME_USERNAME`, `ESPHOME_PASSWORD` | the dashboard's sign-in, when it has one |
| `--ha-server` | `ESPHOME_HA_SERVER` | reach the ESPHome app through this Home Assistant instead |
| `--ha-token` | `ESPHOME_HA_TOKEN` | a Home Assistant long-lived access token, for `--ha-server` |
| `--app` | `ESPHOME_APP` | the app's slug on Home Assistant, when more than one is installed |
| `--enable-write` | `ESPHOME_ENABLE_WRITE` | load the tools that change something |
| `--enable-delete` | `ESPHOME_ENABLE_DELETE` | load the tools that delete too; needs `--enable-write` |
| `--ask` | `ESPHOME_ASK` | ask the person at the client before each change or delete; needs `--enable-write` |
| `--undo`, `--undo-dir` | `ESPHOME_UNDO`, `ESPHOME_UNDO_DIR` | keep what each change changes in a file, which `undo` puts back; needs `--enable-write` |
| `--toolsets` | `ESPHOME_TOOLSETS` | which groups of tools to load; `all` for every one |
| `--allow-tools`, `--deny-tools` | `ESPHOME_ALLOW_TOOLS`, `ESPHOME_DENY_TOOLS` | add or take away tools by name |
| `--listen` | `ESPHOME_LISTEN` | serve over HTTP on this address, in place of stdio |
| `--auth-token` | `ESPHOME_AUTH_TOKEN` | the token an HTTP client must send |
| `--allow-no-auth` | `ESPHOME_ALLOW_NO_AUTH` | serve over HTTP with no token, for anyone who can reach the port |
| `--config` | `ESPHOME_CONFIG` | read settings from this file, in place of `~/.esphome-mcp` |

Without `--enable-write` the connection itself also refuses every command that changes something, whatever tool asked. [Configuration](docs/configuration.md) covers the settings file, HTTP and Docker.

## Use it from Go

```go
conn, err := devicebuilderws.New("https://esphome.example.net", devicebuilderws.Password(username, password), devicebuilderws.ReadsOnly(devicebuilder.IsRead))
if err != nil {
	return err
}
defer conn.Close()

db, err := devicebuilderclient.New(conn)
if err != nil {
	return err
}

devices, err := db.Devices.List(ctx)
```

`ReadsOnly` makes the connection refuse any command that changes something. Leave it out to write. [The Go clients](docs/sdk.md) says what each does and where it comes from.

## How this is built

- I set the design, the scope and the rules, and decide what stays.
- The dashboard's client is generated with [pandorest](https://github.com/katbyte/pandorest) from a description of every Device Builder command, read from its source at the pinned release and kept in `api-defs`. The device client is written from ESPHome's own protocol file.
- The live tests run against a real ESPHome dashboard in Docker, with pretend devices beside it that run ESPHome's own firmware as programs: one sound, one with the faults a running device can have, one that never comes online and one that does not validate.
- CI runs build, unit tests, the live tests, golangci-lint, CodeQL, govulncheck, a Trivy scan of the binary, zizmor, actionlint, yamllint, shellcheck, typos, markdownlint, and a check of the vendored dependencies.

## More

- [Tools](docs/tools.md), [Configuration](docs/configuration.md), [The Go clients](docs/sdk.md), [Development](docs/development.md), [Roadmap](docs/ROADMAP.md)
- [Contributing](CONTRIBUTING.md) and [the changelog](CHANGELOG.md)
