# Roadmap

Pinned to ESPHome 2026.11.3, which ships Device Builder 1.28.2.

## Done

1. **The repo.** Build, lint, CI, release and docs, as home-assistant-mcp has them.
2. **The API document.** Every Device Builder command, its fields and its answer, read from its source at the pinned release. pandorest makes the client from it.
3. **The connection.** The dashboard's socket: sign in with a username and password, or with a Home Assistant token through its app proxy. Long jobs and logs arrive as a stream. Refuses changes unless writes are on.
4. **The test dashboard.** ESPHome in Docker, Home Assistant beside it when asked, and pretend devices that run as programs on the test machine: one sound, one with the faults a running device can have, one that never comes online and one that does not validate. Every read is called against it.
5. **The device client.** Talks to a device directly, written from ESPHome's own protocol file: what it is, its entities, their states and its log, encrypted or not. Keys come from the dashboard and are never shown.

## Next

6. **Tools.** Devices, configs, validate, compile, install, logs, secrets by name, packages, history, labels and the build queue. Changes need `--enable-write`, removals `--enable-delete` as well. Every change takes `dry_run`, and `--undo` keeps a way back.
7. **Audits.** Firmware, offline, security, configs, secrets, fleet, names, discovered devices, device health and Home Assistant.

## Not here

What Home Assistant already knows about ESPHome devices is in home-assistant-mcp: their state, updates waiting and installing them.

## Design rules

1. Read-only unless asked. Removals need a second switch.
2. Tools report; whoever asked judges.
3. Every tool is tested against a real dashboard.
4. No password, token, key or secret value in any answer.
5. Tools are named by what they act on.
6. A small default set; the rest is asked for.
