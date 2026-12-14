# CLI Reference

The Termihomo CLI and TUI share the same management layer. The CLI is useful for remote administration, scripts, and workflows that do not need an interactive interface.

List commands supported by the current build:

```sh
termihomo help
```

## Global options

| Option | Description |
| --- | --- |
| `--lang en` | Use English output and interface |
| `--lang zh-CN` | Use Simplified Chinese output and interface |
| `--help`, `-h` | Show help |

Place the language option before the command:

```sh
termihomo --lang en status
termihomo --lang zh-CN
```

## Application and core

| Command | Description |
| --- | --- |
| `termihomo` | Launch the interactive TUI |
| `termihomo init` | Initialize application config, data, and log directories |
| `termihomo install` | Download and verify a supported Mihomo core |
| `termihomo update` | Update the Termihomo executable with check, download, verification, and installation progress |
| `termihomo uninstall` | Remove the executable and runtime files while keeping user configuration |
| `termihomo version` | Print the version and current platform |

Slow commands (installation, startup/restart, reload, config checks, profile imports/updates, latency tests, shutdown, and uninstall) print stage or start messages to stderr and report completion on success. `update` shows a download progress bar in interactive terminals and stage messages when redirected. Query commands and JSON output remain unchanged.

### Uninstall

`termihomo uninstall` closes the tray and terminal interface, restores system proxy settings owned by Termihomo, removes startup registration, and stops the managed Mihomo process. It removes the current executable, core, logs, and caches while keeping subscriptions, profiles, application settings, and manual backups made with `termihomo config backup`. On Windows, the executable is removed after the command exits.

### Core lifecycle

```sh
termihomo start
termihomo status
termihomo reload
termihomo restart
termihomo stop
termihomo down
```

- `start`: start the Mihomo process managed by Termihomo. Also start the tray if enabled and supported by the current desktop.
- `status`: inspect process and Controller state.
- `reload`: reload configuration in the current process. Changes to startup-level options may require a restart.
- `restart`: stop and start the core again. Existing connections will be interrupted. Also start the tray if enabled and supported; an existing tray is reused.
- `stop`: stop the managed core process and restore system proxy settings owned by Termihomo. Keep the tray and terminal interface open; the tray refreshes to show the stopped state.
- `down`: close the tray and terminal interfaces, stop the core, and restore owned system proxy settings. Keep configuration, tray preferences, and startup registration.

Status can be emitted as JSON:

```sh
termihomo status --json
```

### TUN

```sh
termihomo tun start
termihomo tun stop
termihomo tun status
termihomo tun status --json
```

Enabling TUN usually requires network-administration privileges. Confirm that the operating system and environment meet Mihomo's TUN requirements first.

### System proxy

```sh
termihomo sysproxy start
termihomo sysproxy stop
termihomo sysproxy status
termihomo sysproxy status --json
```

Enabling the system proxy requires the core to be running. Stopping normally restores settings owned by Termihomo. Disabling an external proxy requires interactive confirmation, or `termihomo sysproxy stop --yes` for scripts. External settings are checked for changes after confirmation. `sysproxy start` refuses to overwrite an external proxy.

### Routing mode

```sh
termihomo mode rule
termihomo mode global
termihomo mode direct
termihomo mode status
termihomo mode status --json
```

Routing mode changes and queries require a working core controller. The tray and terminal interface refresh automatically after network changes. JSON fields are language-independent: TUN returns `state`, `available`, `enabled`, `configured`, and `paused`; system proxy returns `available`, `enabled`, and `owned`; routing mode returns `mode`. TUN and system proxy queries still return JSON when unavailable, with `available` set to `false`.

### Platforms and scripting

- System proxy: Windows uses the current user's proxy settings; macOS uses the active network service; Linux currently supports GNOME desktop settings. This system proxy interface is unavailable on Android.
- TUN follows the core's network privileges and authorization requirements on Linux, macOS, and Windows. Android requires a VPN application; these commands do not bypass platform permissions.
- TUN JSON `available` describes current core and privilege availability, not permanent OS capability. `paused` describes a saved TUN resume intention; `tun stop` clears that intention.
- `down` waits up to 10 seconds for interfaces to close and still attempts to stop the core if interface shutdown fails. Interface shutdown and proxy restoration failures return a nonzero exit code.
- Routing mode queries require a working controller. Unsupported proxy platforms and stopped cores are represented as unavailable in the corresponding status query. Invalid configuration, permission, and communication errors may still fail queries.
- Exit codes: `0` for success (including an interactively declined confirmation), `1` for operational failure or missing external-proxy confirmation, and `2` for invalid arguments. Use `--json` only with `status`; among system proxy commands, only `sysproxy stop` accepts `--yes`, to confirm disabling an external proxy.

Example JSON values, not the current machine's state:

```json
{"state":"Paused","available":true,"enabled":false,"configured":false,"paused":true}
{"available":true,"enabled":true,"owned":false}
{"mode":"rule"}
```

The lines correspond to `tun status --json`, `sysproxy status --json`, and `mode status --json`. Each command emits one JSON object.

## Profiles

| Command | Description |
| --- | --- |
| `termihomo profile list` | Show the active profile |
| `termihomo profile add URL` | Add and apply a subscription |
| `termihomo profile import FILE` | Import and apply a local YAML profile |
| `termihomo profile update` | Refresh the active subscription |

Examples:

```sh
termihomo profile add "https://example.com/your-subscription"
termihomo profile import ./config.yaml
termihomo profile update
```

Subscription URLs may contain personal credentials. Do not put real URLs in public scripts, Issues, or logs.

For non-interactive execution, append `--yes` to supported mutation commands to skip confirmation prompts:

```sh
termihomo profile update --yes
termihomo profile import ./config.yaml --yes
```

If an operation replaces the active profile, back up important configuration first.

## Proxies and policy groups

| Command | Description |
| --- | --- |
| `termihomo proxy list` | List proxies and policy groups |
| `termihomo proxy select GROUP OPTION` | Select an option in a Selector group |
| `termihomo proxy test NAME [URL]` | Test the delay of a proxy |
| `termihomo proxy gmail` | Check Google HTTPS, Gmail IMAP and both SMTP connections on each node |
| `termihomo proxy gmail --usable` | Print only the quoted names of nodes that pass IMAP and at least one SMTP check |

Start Mihomo first. In the TUI, press **e** on Overview, then **g** to scan nodes. Press **v** to switch views, **r** to repeat or **Esc** to cancel and return.

Restart Mihomo once with the new Termihomo build to enable parallel checks. Up to eight nodes run at once with a 28-second batch limit. Results appear in completion order. An ellipsis indicates a timeout. At the deadline only completed nodes are shown.

Google HTTPS (443) is a reference only. A node qualifies if `imap.gmail.com:993` returns an IMAP OK greeting over TLS and `smtp.gmail.com` accepts SMTP over TLS on 465 or STARTTLS on 587. Use a port your mail client supports. Checks verify certificates without signing in or sending mail. They do not guarantee account access or delivery. The scan uses the private probe selector and does not change your selected route.


Examples:

```sh
termihomo proxy list
termihomo proxy select "Proxy" "Hong Kong"
termihomo proxy test "Hong Kong"
```

Group and option names must match the active configuration. Direct selection through this command is supported for Selector groups.

## Rules and logs

```sh
termihomo rules
termihomo rules --json
termihomo logs
termihomo logs -f
```

- `rules` lists active rules in evaluation order.
- `rules --json` prints JSON for scripts.
- `logs` shows recent Mihomo logs.
- `logs -f` follows new log entries.

## Configuration validation and backup

```sh
termihomo config check
termihomo config backup
```

- `config check` checks local geodata SHA-256 digests before asking Mihomo to validate the managed configuration. If file size or modification time changes, Termihomo checks the new file format and keeps valid external updates. If the metadata is unchanged but the digest differs, Termihomo restores that file from the bundled snapshot.
- `config backup` backs up the generated runtime configuration and prints the backup path.

This backup covers the generated runtime config; it is not an export of every profile and application data file. See [Configuration and data](CONFIGURATION.en.md) for storage locations.

## Exit status

CLI commands return exit code `0` on success and a non-zero code for invalid arguments, execution failures, or validation errors. Scripts can use the process exit code to detect failures.
