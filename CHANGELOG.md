# Changelog

## Unreleased

- **See what would load, and check the connection.** `esphome-mcp tools` lists the tools the flags give; `info` checks the address and sign-in.
- **`config_validate` answers plain lines.** The validator's colour codes are left out.
- **`--ask` asks you before each change.** Beside `--enable-write`, each change and delete waits for your yes at the client.
- **Built on go-kt 0.12.1 and pandorest 0.19.0.** Over HTTP it also serves clients on the newest MCP version.
- **One settings file, in your home folder.** Breaking: one in the current folder is no longer read; `--config` names another.
- **A name in the settings file that is no setting stops the start.** Before, it did nothing.
- **`LOG` works in the settings file,** and `--log` on the command line.
- **`--read-only` is gone.** Breaking: drop it, as every tool only reads unless `--enable-write` is given.
- **A mistyped settings line is no longer logged.** The error names the file, not the line, which may hold a key.

## 0.2.1 (2026-12-20)

- **Built with Go 1.27.5.** It fixes six flaws in Go's web code that 0.2.0 was built with.

## 0.2.0 (2026-12-20)

- **Ask a device itself.** `device_info`, `device_states` and `device_logs` show its firmware, its readings now and its live log.
- **Find out why a device is offline or crashed.** `device_troubleshoot` and `device_backtrace`.
- **Go back to an earlier configuration.** `config_history` and `config_version` show the saved ones; `config_restore` puts one back, or a deleted one.
- **Rename, copy, archive, delete and label devices.** The `manage` toolset; deleting needs `--enable-delete`.
- **Look up components and boards.** The `catalog` toolset, with `yaml_search` across every configuration.
- **See what fills a firmware's memory.** `firmware_analyze_memory`.
- **`secrets.yaml` stays out of reach.** No tool reads, changes or searches it, and a password written in place is hidden in searches.

## 0.1.3 (2026-12-20)

- **Lighter on a big dashboard.** Reading a long list of devices or jobs uses less memory than before.

## 0.1.2 (2026-12-19)

- **A flash is reported only when it finishes.** `firmware_install` waits for the upload, not just the build, and shows why a failed one failed.
- **`device_list` no longer calls everything online.** A device the dashboard has not heard from reads offline.
- **See and clear build jobs.** `firmware_jobs` lists them; `firmware_cancel`, `firmware_clean` and `firmware_reset_build_env` stop or clear them.

## 0.1.1 (2026-12-16)

- **Your settings file reads again.** A name spelled with dashes like the flags, such as `ha-server`, no longer drops the whole file.

## 0.1.0 (2026-12-16)

- **An MCP server for ESPHome devices.** `serve` runs it for an AI client such as Claude Code; every tool only reads until `--enable-write`.
- **Find your devices.** `device_list` shows them online or not, with the ones waiting to be adopted.
- **Read, check and change a device's configuration.** `config_read`, `config_validate`, `config_write` and `config_create`, each change with `dry_run` and `--undo`.
- **Build and flash firmware.** `firmware_install` builds a configuration and installs it, over the air or over a serial port.
- **A Go client for the ESPHome dashboard.** Every Device Builder command, generated from its source and tested against a real dashboard.
- **A Go client for a device.** Read its info, entities, states and logs over the device's own connection, encrypted or not.
