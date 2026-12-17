# Changelog

## 0.1.1 (2026-12-16)

- **Your settings file reads again.** A name spelled with dashes like the flags, such as `ha-server`, no longer drops the whole file.

## 0.1.0 (2026-12-16)

- **An MCP server for ESPHome devices.** `serve` runs it for an AI client such as Claude Code; every tool only reads until `--enable-write`.
- **Find your devices.** `device_list` shows them online or not, with the ones waiting to be adopted.
- **Read, check and change a device's configuration.** `config_read`, `config_validate`, `config_write` and `config_create`, each change with `dry_run` and `--undo`.
- **Build and flash firmware.** `firmware_install` builds a configuration and installs it, over the air or over a serial port.
- **A Go client for the ESPHome dashboard.** Every Device Builder command, generated from its source and tested against a real dashboard.
- **A Go client for a device.** Read its info, entities, states and logs over the device's own connection, encrypted or not.
