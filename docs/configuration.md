# Configuration

How the dashboard is reached, and where settings can live. Every setting is in the [README](../README.md#settings).

## The dashboard

There are two ways in. Give one.

**Straight to the dashboard.** Give its address as a browser takes it, with `--server` (`ESPHOME_SERVER`): `https://esphome.example.net`. A dashboard started with a username and password needs both, with `--username` and `--password`.

**Through Home Assistant.** The ESPHome app on Home Assistant OS has no address of its own, so give Home Assistant's with `--ha-server` (`ESPHOME_HA_SERVER`) and a long-lived access token with `--ha-token` (`ESPHOME_HA_TOKEN`). Make the token in Home Assistant under your profile, Security. The app is found by itself; with more than one installed, name it with `--app` (`ESPHOME_APP`).

`esphome-mcp info` checks the address and the sign-in, and prints the ESPHome version the dashboard runs.

## Devices

The `live` tools ask a device itself, at the address the dashboard has for it. A device that encrypts its API is asked with its key, which the dashboard reads from the device's configuration. The key is never shown.

## Settings file

A `.esphome-mcp` file in your home directory holds settings. Each line is `NAME=value`, named as the environment names it, with or without `ESPHOME_`, or as the flag is:

```env
SERVER=https://esphome.example.net
USERNAME=...
PASSWORD=...
```

A flag or an environment variable beats the file. `--config` (`ESPHOME_CONFIG`) names another file to read in its place. No file in the current directory is read.

A name in the file that is no setting stops the start, and says which.

## Changing things

Every tool only reads unless `--enable-write` (`ESPHOME_ENABLE_WRITE`) is given, and none deletes without `--enable-delete` beside it. Without `--enable-write` the connection itself also refuses every command that changes something.

- Every change takes `dry_run`, which says what it would do and changes nothing.
- `--ask` has each change and delete wait for your yes at the client. A client that cannot ask is refused those calls.
- `--undo` has each change keep what it changed in a file first, and answer the file. The `undo` tool takes it to put things back. The files go in `~/.local/state/esphome-mcp/undos`, or `--undo-dir`.

## Serving over HTTP

`serve --listen :8080` serves MCP over HTTP at `/mcp`, with `GET /healthz` beside it, in place of stdio. Clients must send `Authorization: Bearer` with the value of `ESPHOME_AUTH_TOKEN`. The server will not start without one unless `--allow-no-auth` is given.

```bash
claude mcp add --transport http esphome http://esphome-mcp:8080/mcp --header "Authorization: Bearer $ESPHOME_AUTH_TOKEN"
```

## Docker

Each release publishes an image for amd64 and arm64 to `ghcr.io/katbyte/esphome-mcp`, tagged `vX.Y.Z`, `vX.Y` and `latest`. It serves over HTTP, runs as a user that is not root, and has a health check.

`docker-compose.yml` runs it as an always-on service and reads its secrets from `.env`. Set `ESPHOME_SERVER` in the compose file, then:

```bash
cp .env.example .env      # fill in the sign-in and ESPHOME_AUTH_TOKEN
docker compose up -d
```

`make docker` builds the same image from source.

## Logging

`--log` (`ESPHOME_LOG`) sets how much is logged: warnings alone unless it says `INFO` or `DEBUG`. The version the server started as is logged at every level.
