# Configuration

The daemon reads a JSON configuration file. All settings are optional; missing
keys keep their defaults.

## File discovery

1. `--config=PATH` / `-c PATH` — explicit path. The daemon exits if it does not exist or is invalid.
2. `/etc/framework-powerd/config.json`
3. `~/.config/framework-powerd/config.json`
4. No file found — built-in defaults are used.

## Legacy keys

The `ollama` section from 1.2 and earlier is ignored. Ollama monitoring was
removed in 1.3; the JSON decoder tolerates unknown keys, so the daemon still
starts, but the section has no effect. Remove it to keep the file accurate.

The `pricing` section is used again since 1.6 for the LLM cost estimates.

## CLI precedence

Only flags that were explicitly provided override the file. A flag whose value
happens to equal the built-in default still counts as explicit.

| Flag | Overrides |
|---|---|
| `--address` | `server.address` |
| `--port` | `server.port` |
| `--idle-timeout` | `server.idle_timeout` |
| `--jwt-secret` / `JWT_SECRET` | `server.jwt_secret` |
| `--debug` | verbose logging (no config equivalent) |
| `--disable-auth` | disables auth entirely (insecure) |

`framework-powerd --version` prints the build version.

## Reference

### `server`

| Key | Type | Default | Description |
|---|---|---|---|
| `address` | string | `localhost` | Bind address. Use `0.0.0.0` for LAN access. |
| `port` | int | `8080` | HTTP port, 1–65535. |
| `jwt_secret` | string | `""` | HMAC secret for JWT auth. Empty requires `--disable-auth`. |
| `idle_timeout` | duration | `5m` | Input inactivity before idle tunables are applied. |

### `power`

| Key | Type | Default | Description |
|---|---|---|---|
| `platform_profile` | string | `performance` | ACPI platform profile: `performance` or `balanced`. |

The profile is applied through `powerprofilesctl`. EPP is re-asserted to
`balance_performance` and the scaling governor to `powersave` after the switch,
because PPD versions differ in which CPU settings they touch. GPU DPM is not
changed and remains on `auto`. The secondary idle/active tunables are independent
of this profile.

### `smartd`

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `false` | Watch smartd journal messages. |
| `service_unit` | string | `smartd.service` | Journald unit to follow. |
| `notify_service` | string | `""` | Optional HA notify service used by the integration for new warnings. |
| `alert_retention` | duration | `168h` | How long a sticky alert stays visible after it was last seen. |
| `state_file` | string | `/var/lib/framework-powerd/alerts.json` | Persisted alert state. |

Alerts are de-duplicated per device and category, keep `first_seen`,
`last_seen` and `count`, and survive daemon restarts. A critical alert is not
silently dropped after 30 seconds anymore.

### `nvme`

Direct NVMe SMART polling, independent of smartd journal messages.

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `true` | Poll NVMe health directly. |
| `poll_interval` | duration | `15m` | Poll interval. |
| `warn_percentage_used` | int | `80` | Wear warning threshold in percent. |
| `crit_percentage_used` | int | `90` | Wear critical threshold in percent. |
| `warn_available_spare` | int | `10` | Spare-capacity warning threshold in percent. |
| `warn_temperature_c` | int | `70` | Temperature warning threshold. |
| `crit_temperature_c` | int | `80` | Temperature critical threshold. |
| `warn_err_log_entries` | int | `1` | Error-log warning threshold. |
| `crit_err_log_entries` | int | `10` | Error-log critical threshold. |
| `max_media_errors` | int | `0` | Allowed media/data-integrity errors before critical. |

The poller uses `nvme smart-log --output-format=json` first and falls back to
`smartctl --json=o -a`. If neither tool is installed, polling is disabled and a
warning is logged. Health is exposed at `/status.nvme` and `/nvme/stats`.

### `llm`

LLM request accounting. The data source is a reverse proxy access log (Caddy
JSON format) in front of `llama-server`; see [LLM Request Accounting](llm.md).

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `false` | Enable LLM request accounting. |
| `access_log` | string | `/var/log/caddy/llm-access.log` | Path to the proxy access log. |
| `groups` | list | `[]` | Named IP groups: `{"name": "home", "cidrs": [...]}`. |
| `exclude_ips` | list | `[]` | IPs that are never counted. |
| `counted_paths` | list | inference paths | Only these request paths are counted. |
| `history_days` | int | `30` | Days of history to keep, including today. |
| `state_file` | string | `/var/lib/framework-powerd/llm.json` | Persisted accounting state. |
| `save_interval` | duration | `1m` | Periodic flush interval. |
| `ignore_local_ip` | bool | `true` | Skip loopback traffic. |

The access log must be readable by the daemon. `/var/log/caddy` is often
root-only; the shipped unit runs as root. Otherwise grant the daemon user read
access to the file.

### `pricing`

| Key | Type | Default | Description |
|---|---|---|---|
| `energy_price_per_kwh` | float | `0.30` | Energy price used for LLM cost estimates. |
| `currency` | string | `EUR` | ISO 4217 code used as the cost sensor unit. |

### `gpu`

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `false` | Enable AMD GPU sysfs monitoring and FCLK control. |
| `poll_interval` | duration | `5s` | Poll interval for GPU/CPU metrics and FCLK reconciliation. |
| `fclk_mode` | string | `auto` | `auto`, `highest` or `fixed`. A non-auto mode requires `enabled: true`. |
| `fclk_index` | int | unset | DPM index to pin. Required when `fclk_mode` is `fixed`; cleared in `auto`/`highest`. |

`auto` observes the driver-selected Data Fabric clock without writing on
startup. Setting `auto` through the API writes `power_dpm_force_performance_level=auto`.
`highest` resolves the maximum numeric index from `pp_dpm_fclk` on every apply;
`fixed` pins a specific index. The daemon writes `manual` first, writes only the
selected index to `pp_dpm_fclk`, and polls both files for up to two seconds for
the active `*` entry. The star reports the currently measured FCLK, which can
lag behind the limit accepted by the kernel. Other clock domains are not
changed. A rejected write or wrong performance level restores the previous
configuration, returns an error and is not persisted. If the write succeeds and
the level is `manual` but the new clock has not become active within the poll
window, the target is still persisted, remains `retrying` with `last_error` and
is rechecked or reapplied on later polls until the read-back confirms it. If
the driver never reports the target as active, this state remains degraded and
the target is reasserted each poll rather than silently reported as healthy.

After startup, non-auto selections wait 30 seconds before the first attempt, so
early firmware rejection does not lose the workaround. Failed attempts retry on
GPU polls and drift from the selected state is repaired. A fixed index that
disappears after a firmware update is reported as an error rather than replaced.
Pinning FCLK raises idle power slightly. It is a workaround for the Strix Halo
GPU+NPU Data Fabric sync-flood issue, not a guarantee: current BIOS/PMFW releases
may contain the underlying fix, and some systems still fail with FCLK held.

### `npu`

AMD XDNA NPU telemetry through the accel DRM interface; see
[AMD XDNA NPU Monitoring](npu.md).

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `false` | Enable NPU monitoring. |
| `poll_interval` | duration | `15s` | Query interval, minimum 1s. Each query resumes the device briefly. |
| `device` | string | `""` | Accel device node. Empty auto-detects `/dev/accel/accel*`. |

The kernel restricts the power-mode ioctl to root, so
`POST /npu/power-mode` only works when the daemon runs as root.

### `fan`

EC fan control; see [EC Fan Control](fan.md).

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `false` | Enable fan control. |
| `mode` | string | `curve` | `auto` keeps the EC curve, `curve` runs the daemon curve. |
| `min_duty_percent` | int | `50` | Duty floor below `start_temp_c`. 0 or unset means 50. |
| `start_temp_c` | int | `75` | Temperature where the ramp starts. |
| `full_temp_c` | int | `90` | Temperature that reaches 100 % duty. |
| `critical_temp_c` | int | `90` | Hottest sensor that forces 100 %. |
| `board_critical_temp_c` | int | `85` | Mainboard sensor that forces 100 %. |
| `hysteresis_c` | int | `3` | Band to clear before the fan falls. |
| `fall_step_percent` | int | `3` | Maximum decrease per update. |
| `poll_interval` | duration | `5s` | Sensor and control interval, minimum 1 s. |

The shipped systemd unit returns the fan to the EC with `ExecStopPost` on stop,
crash and watchdog kill.

### `led`

RGB keyboard backlight control through `framework_tool --rgbkbd`. The effects
are independent of the fan curve and off by default.

| Key | Type | Default | Description |
|---|---|---|---|
| `mode` | string | `off` | `off`, `white` for chassis inspection, or `rainbow` for the moving effect. |
| `frame_interval` | duration | `50ms` | Rainbow frame interval, 25 ms–5 s. |

Rainbow interpolates RGB values between the eight palette colors, so movement is smooth rather than stepped. Off performs no writes on startup. White and rainbow can also be selected at runtime through `/led/mode`. Shutdown stops the animation and turns the LEDs off.

### `network_audit`

Automatic local listening-port and firewall inventory. No ports or services need
to be listed; everything is discovered. Enabled by default.

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `true` | Inventory listening sockets and local firewall rules. |
| `poll_interval` | duration | `30s` | Inventory interval, minimum 1 s. |

Listening sockets come from procfs and are mapped to their owning PID, systemd
unit and, when available, Docker/Podman container name through the local runtime
socket. Firewall rules are read from `nft --json list ruleset`, with
`iptables`/`firewalld` as fallbacks. No active network scan is performed.

### `metrics`

| Key | Type | Default | Description |
|---|---|---|---|
| `persist` | bool | `true` | Persist the 24h/7d ring and lifetime counter. |
| `state_file` | string | `/var/lib/framework-powerd/metrics.json` | Atomic JSON state path. Required when `persist` is true. |
| `save_interval` | duration | `5m` | Periodic flush interval. |

The systemd unit creates `/var/lib/framework-powerd` via
`StateDirectory=framework-powerd`. When running the binary manually as a
non-root user, either point `state_file` to a writable path or set
`persist: false`.

### `peripherals`

Optional overrides for the peripheral power estimator. Zero values mean
"auto-detect / use the built-in default".

| Key | Type | Description |
|---|---|---|
| `vrm_loss_percent` | float | VRM loss correction in percent. |
| `fan_idle_rpm` | int | Idle fan RPM used to estimate fan power. |
| `nvme_idle_watts` | float | Per-NVMe idle power. |
| `nvme_active_watts` | float | Per-NVMe active power. |
| `wifi_idle_watts` | float | Wi-Fi idle power. |
| `wifi_active_watts` | float | Wi-Fi active power. |

## Validation

Validation runs at startup. The `nvme`, `npu`, `fan`, `network_audit` and `llm` checks apply
only when their section is enabled, and `pricing` is checked when LLM accounting
is enabled. Invalid values abort startup instead of silently falling back, with
two exceptions: an unparsable or non-positive `gpu.poll_interval` falls back to
5 s because GPU monitoring has no validation, and `metrics.save_interval` is
only checked when `metrics.persist` is true. `smartd.alert_retention` is checked
whenever it is set.

- `server.port` must be 1–65535; `server.idle_timeout` must be a positive Go
  duration.
- `power.platform_profile` must be `performance` or `balanced`.
- `smartd.alert_retention` must be a positive duration.
- `metrics.state_file` must be set and `metrics.save_interval` must be a
  positive duration when `metrics.persist` is true.
- `nvme.poll_interval` must be positive. `warn_percentage_used` and
  `crit_percentage_used` are 0–100 and the warning threshold must be lower;
  `warn_available_spare` is 0–100; temperature thresholds must be positive with
  the warning below the critical value; error thresholds must not be negative
  and the warning must be below the critical value.
- `npu.poll_interval` must be at least 1 s when set; `npu.device` must point
  into `/dev/accel`.
- `fan.mode` must be `auto` or `curve`; `min_duty_percent` and
  `fall_step_percent` are 0–100; `full_temp_c` must be above `start_temp_c`;
  `critical_temp_c` must not be below `full_temp_c`; `board_critical_temp_c`
  is 0–125; `hysteresis_c` is 0–30; `poll_interval` must be at least 1 s.
- `network_audit.poll_interval` must be at least 1 s when set.
- `led.mode` must be `off`, `white` or `rainbow`; `led.frame_interval` must be
  between 25 ms and 5 s when set.
- `llm.access_log` must be set and `counted_paths` must not be empty when LLM
  accounting is enabled; `history_days` must not be negative; group names must
  be non-empty and unique (case-insensitive); group CIDRs must be valid CIDRs
  or IPs; `exclude_ips` entries must be valid IPs; `save_interval` must be a
  positive duration.
- When LLM accounting is enabled, `pricing.energy_price_per_kwh` must not be
  negative and `pricing.currency` must be a three-letter ISO 4217 code.

## Example

```json
{
  "server": {
    "address": "localhost",
    "port": 8080,
    "jwt_secret": "",
    "idle_timeout": "5m"
  },
  "power": {
    "platform_profile": "performance"
  },
  "smartd": {
    "enabled": true,
    "service_unit": "smartd.service",
    "notify_service": "notify.mobile_app_phone",
    "alert_retention": "168h",
    "state_file": "/var/lib/framework-powerd/alerts.json"
  },
  "nvme": {
    "enabled": true,
    "poll_interval": "15m",
    "warn_percentage_used": 80,
    "crit_percentage_used": 90,
    "warn_available_spare": 10,
    "warn_temperature_c": 70,
    "crit_temperature_c": 80,
    "warn_err_log_entries": 1,
    "crit_err_log_entries": 10,
    "max_media_errors": 0
  },
  "gpu": {
    "enabled": true,
    "poll_interval": "5s"
  },
  "npu": {
    "enabled": false,
    "poll_interval": "15s",
    "device": ""
  },
  "fan": {
    "enabled": false,
    "mode": "curve",
    "min_duty_percent": 50,
    "start_temp_c": 75,
    "full_temp_c": 90,
    "critical_temp_c": 90,
    "board_critical_temp_c": 85,
    "hysteresis_c": 3,
    "fall_step_percent": 3,
    "poll_interval": "5s"
  },
  "led": {
    "mode": "off",
    "frame_interval": "50ms"
  },
  "network_audit": {
    "enabled": true,
    "poll_interval": "30s"
  },
  "metrics": {
    "persist": true,
    "state_file": "/var/lib/framework-powerd/metrics.json",
    "save_interval": "5m"
  },
  "llm": {
    "enabled": false,
    "access_log": "/var/log/caddy/llm-access.log",
    "ignore_local_ip": true,
    "exclude_ips": [],
    "groups": [
      {"name": "home", "cidrs": ["192.168.0.0/16"]},
      {"name": "vpn", "cidrs": ["10.8.0.0/24"]}
    ],
    "counted_paths": [
      "/v1/chat/completions",
      "/chat/completions",
      "/v1/completions",
      "/completions",
      "/v1/responses",
      "/v1/messages",
      "/v1/embeddings",
      "/embedding"
    ],
    "history_days": 30,
    "state_file": "/var/lib/framework-powerd/llm.json",
    "save_interval": "1m"
  },
  "pricing": {
    "energy_price_per_kwh": 0.30,
    "currency": "EUR"
  },
  "peripherals": {
    "vrm_loss_percent": 7,
    "fan_idle_rpm": 2000
  }
}
```

A ready-to-copy file lives at [`configs/config.example.json`](../configs/config.example.json).
It ships with LLM accounting disabled. Enable it only after installing the
Caddy snippet described in [LLM request accounting](llm.md); without the
snippet the access log never appears and the sensors stay at zero.

CLI flags and environment overrides are runtime-only. A configuration update
through Home Assistant or `PUT /config` writes the file-backed values and does
not copy `--address`, `--port`, `--idle-timeout` or `JWT_SECRET` into the file.

## Home Assistant sync

The file-backed configuration is mirrored to Home Assistant through
`/status.config` and `GET /config`. Partial updates through `PUT /config` are
validated, written atomically with mode `0600`, and applied live for the platform
profile, fan mode and LED mode. All other changes are saved and report
`restart_required`; use the **Restart Daemon** button or restart the service.
`server.jwt_secret` is never exposed, and `server.address`/`server.port` are
read-only through the API so Home Assistant cannot lock itself out.

The full configuration is available as attributes of the **Configuration**
sensor; `framework_powerd.set_config` accepts a partial JSON object for options
without a dedicated entity. See [Home Assistant entities](home_assistant.md).

## Credentials

Prefer `server.jwt_secret` or the `JWT_SECRET` environment variable over a
command-line secret: command-line arguments are visible in the process list.
`make install` creates `/etc/framework-powerd/env` (mode `600`) with a random
`JWT_SECRET`; the shipped unit loads it via `EnvironmentFile`.
See [Security](security.md).
