# Tools

esphome-mcp has 38 tools: 20 that read, 16 that write and 2 that delete. Each is named for what it acts on, then what it does: `device_list`, `config_write`, `firmware_install`.

A session only reads until it is told it may do more. Tools that write load with `--enable-write`, and tools that delete only with `--enable-delete` as well. Every write takes `dry_run`, which says what it would do and changes nothing. With `--undo`, each change keeps what it changed in a file, and the `undo` tool puts it back.

With `--ask` / `ESPHOME_ASK` beside `--enable-write`, each call of a tool that writes or deletes runs only when the person at the client says yes. A dry run changes nothing and is not asked about. A client that cannot ask is refused those calls.

No tool reads, changes or searches `secrets.yaml`, and a password or key written into a configuration is hidden in searches and old versions.

`esphome-mcp tools` lists what the flags given would load, and needs no dashboard. This page is written from the tools themselves by `go test ./cli/ -run TestTheToolsPageIsWhatIsRegistered -update`, and that test fails while it is out of date.

## Toolsets

**The default is `core` and `config`: 4 tools that read, about 600 tokens.** Every tool's description takes room in a client's context before anyone asks a question, so `--toolsets` loads only the sets a session needs, and `core` always comes along.

| toolset | tools | with core | ~tokens with core |
|---|---|---|---|
| [`core`](#core) | 3 | 3 | 500 |
| [`config`](#config) | 9 | 12 | 1,900 |
| [`live`](#live) | 5 | 8 | 1,400 |
| [`history`](#history) | 4 | 7 | 1,100 |
| [`manage`](#manage) | 11 | 14 | 2,100 |
| [`catalog`](#catalog) | 6 | 9 | 1,400 |
| `all` | 38 | 38 | 5,900 |

Tokens are what the model sees: each tool's name, description and inputs, measured over a real `tools/list` at four bytes a token, with every tool in the set loaded. A session that only reads loads fewer.

`--toolsets` also takes a family, every tool whose name starts with it: `device`, `config`, `firmware` and so on. `--allow-tools` adds single tools by name and `--deny-tools` takes them away.

## core

| tool | needs | what it does |
|---|---|---|
| `device_list` | nothing | List the devices the dashboard has a configuration for: whether each is online, the ESPHome version its firmware was built with, whether newer firmware or unbuilt changes are waiting, and whether the dashboard talks to it with an encryption key. |
| `config_read` | nothing | Read a device's configuration: its YAML as the dashboard's editor shows it, with !secret references left as they are. |
| `undo` | `--enable-write` | Put back a device's configuration as it was before a change made with --undo, from the undo file the change answered. |

## config

| tool | needs | what it does |
|---|---|---|
| `config_validate` | nothing | Check a device's configuration without building firmware: whether it compiles, and the validator's lines. |
| `config_create` | `--enable-write` | Make a configuration for a device that has none, from a name and its YAML: for a device flashed elsewhere that device_list shows as adoptable, or a new one. |
| `config_write` | `--enable-write` | Write a device's configuration whole, replacing what is there with the content given. |
| `firmware_install` | `--enable-write` | Build a device's firmware from its configuration and flash it, over the air by default or over a serial port. |
| `firmware_jobs` | nothing | List the dashboard's build and flash jobs: each job's type (compile, upload, install), its state, and the job it waits for. |
| `firmware_cancel` | `--enable-write` | Stop a running or queued build or flash job, by its id from firmware_jobs. |
| `firmware_clean` | `--enable-write` | Delete a device's build files so its next build starts from scratch. |
| `firmware_reset_build_env` | `--enable-write` | Reset the whole build environment the dashboard shares across devices. |
| `firmware_analyze_memory` | `--enable-write` | Build a device's firmware and say how much flash and memory each part of it takes, to find what to cut when a build no longer fits. |

## live

| tool | needs | what it does |
|---|---|---|
| `device_info` | nothing | Ask a device itself what it is: the firmware it really runs and when it was built, its MAC address, model and project. |
| `device_states` | nothing | Read a device's entities and their values now, from the device itself: each sensor's reading, each switch on or off, each light's brightness. |
| `device_logs` | nothing | Read a device's live log for a while: what it is doing, its errors and warnings, and why it restarted. |
| `device_troubleshoot` | nothing | Find out why the dashboard cannot reach a device: whether its name is found, what it announces on the local network, and whether it answers a ping. |
| `device_backtrace` | nothing | Turn the crash lines a device printed when it restarted into the places in the code they point to, using the firmware the dashboard built for it. |

## history

| tool | needs | what it does |
|---|---|---|
| `config_history` | nothing | List the saved versions of a device's configuration, newest first: the dashboard keeps one each time it is changed. |
| `config_version` | nothing | Show one saved version of a device's configuration, by its sha from config_history: the whole YAML as it was then, or with diff how it differs from the configuration now. |
| `config_deleted` | nothing | List the configurations that were deleted but whose saved versions the dashboard still keeps. |
| `config_restore` | `--enable-write` | Put back a saved version of a device's configuration, or bring back a deleted one. |

## manage

| tool | needs | what it does |
|---|---|---|
| `device_rename` | `--enable-write` | Rename a device, or change only the name shown for it. |
| `device_clone` | `--enable-write` | Copy a device's configuration to make another device like it, under a new name. |
| `device_archive` | `--enable-write` | Archive a device the dashboard should stop showing, keeping its configuration aside, or with unarchive bring one back. |
| `device_archived` | nothing | List the devices that were archived: put aside, no longer shown, their configuration kept. |
| `device_delete` | `--enable-delete` | Delete a device's configuration and its build files from the dashboard. |
| `device_ignore` | `--enable-write` | Stop listing a device the dashboard found on the network but has no configuration for, as a neighbour's, or with unignore list it again. |
| `device_set_labels` | `--enable-write` | Set the labels a device has, replacing the ones it had: the dashboard's way of grouping devices. |
| `label_list` | nothing | List the labels the dashboard groups devices with. |
| `label_create` | `--enable-write` | Make a label to group devices with, which device_set_labels then puts on them. |
| `label_update` | `--enable-write` | Rename a label or change its colour. |
| `label_delete` | `--enable-delete` | Delete a label, taking it off every device that has it. |

## catalog

| tool | needs | what it does |
|---|---|---|
| `component_list` | nothing | Search the components a configuration can use: sensors, displays, buses and the rest ESPHome supports, as the dashboard's catalog has them. |
| `component_get` | nothing | Show what components take: each setting, its type and default, whether it is required, and the values it allows. |
| `board_list` | nothing | Search the boards a configuration can build for, as the dashboard's catalog has them. |
| `board_get` | nothing | Show a board: its chip, memory and connections, and each pin with what it can do and whether the board already uses it. |
| `yaml_search` | nothing | Find text across every device's configuration: which devices use a component, a pin or a setting, with the lines it is on. |
| `dashboard_version` | nothing | Say which ESPHome version the dashboard builds firmware with, and its own version. |
