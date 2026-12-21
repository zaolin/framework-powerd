# REST API

Default base URL: `http://localhost:8080`.

Authentication uses a JWT Bearer token when `server.jwt_secret` is set:

```bash
export TOKEN=$(framework-powerd token --jwt-secret="mysecret")
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/status
```

`/healthz` is intentionally unauthenticated. All other endpoints require a
valid token. Non-Bearer schemes are rejected.

## Rate limiting

`POST /mode`, `POST /activity`, `POST /npu/power-mode`, `POST /fan/mode`,
`POST /gpu/fclk-mode`, `POST /led/mode`, `PUT /config` and
`POST /daemon/restart` allow **1 request/second with a burst of 5** per client
IP. Exceeding it returns
`429 Too Many Requests`.

All JSON responses set `Cache-Control: no-store`.

## `GET /healthz`

Liveness/readiness probe. No authentication. Safe for systemd, uptime checks
and monitoring.

```bash
curl http://localhost:8080/healthz
```

```json
{
  "status": "ok",
  "version": "1.12.0",
  "uptime_seconds": 12345.6,
  "is_idle": false,
  "power_sample_age_seconds": 1.2,
  "memory_used_percent": 57.1,
  "monitors": {
    "turbostat": "ok",
    "smartd": true,
    "nvme": "ok",
    "llm": "ok",
    "npu": "ok",
    "fan": "curve",
    "gpu": true,
    "gpu_fclk": "auto",
    "network": "ok",
    "led": "disabled"
  },
  "metrics_state": {
    "enabled": true,
    "state_file": "/var/lib/framework-powerd/metrics.json",
    "last_saved_at": "2026-10-19T14:30:00Z"
  }
}
```

- `status` is `ok` or `degraded`.
- `monitors.turbostat` is `ok`, `stale` (no sample for more than 15 s) or
  `waiting` (no sample yet).
- `status` becomes `degraded` when turbostat is stale, still waiting after the
  30-second startup grace period, the last metrics write failed, LLM accounting,
  NPU monitoring, fan control, network auditing or LED control reports `error`,
  or any NVMe device is `warning`/`critical`.
- `monitors.nvme` is `disabled`, `ok`, `warning` or `critical`.
- `monitors.llm` is `disabled`, `ok`, `waiting` or `error`. Only `error`
  degrades the status; `waiting` is normal before the first counted request.
- `monitors.npu` is `disabled`, `absent`, `waiting`, `ok` or `error`. A missing
  device (`absent`) does not degrade the status.
- `monitors.fan` is `disabled`, `unsupported`, `waiting`, `auto`, `curve` or
  `error`. Missing `framework_tool` reports `unsupported` and does not degrade
  the status.
- `monitors.network` is `disabled`, `waiting`, `ok` or `error`. The network
  inventory is enabled by default and needs no configured port list.
- `monitors.led` is `disabled`, `unsupported`, `waiting`, `ok` or `error`.
  `off` reports `disabled`; missing `framework_tool` reports `unsupported`
  without degrading the daemon.
- `monitors.gpu_fclk` is `disabled`, `unsupported`, `waiting`, `auto`,
  `highest`, `fixed` or `error`. `waiting` is the startup delay before a pinned
  mode is applied; `unsupported` does not degrade the daemon, while `error`
  does.
- `last_error` is omitted while persistence is healthy.

## `GET /status`

Full daemon state. Requires auth.

```json
{
  "mode": "performance",
  "tunable_mode": "performance",
  "is_idle": false,
  "seconds_until_idle": 241.5,
  "is_game_running": true,
  "is_game_paused": false,
  "is_remote_play": false,
  "game_pid": 4242,
  "uptime": "3h12m4s",
  "uptime_seconds": 11524,
  "power": {
    "current": {
      "pkg_watt": 18.4,
      "cor_watt": 3.1,
      "gfx_watt": 0,
      "ram_watt": 1.2,
      "estimated_total_watts": 27.5,
      "peripheral_watts": 6.7
    },
    "energy_24h_kwh": 0.412,
    "energy_7d_kwh": 2.871,
    "lifetime_energy_kwh": 42.125
  },
  "memory": {
    "total_bytes": 50010562560,
    "free_bytes": 8589934592,
    "available_bytes": 21474836480,
    "used_bytes": 28535726080,
    "used_percent": 57.06
  },
  "network_devices": [
    {"interface": "wlan0", "power_control": "on"}
  ],
  "gpu": {
    "vram_used_bytes": 2984828928,
    "vram_total_bytes": 17179869184,
    "vram_free_bytes": 14195040256,
    "vram_used_percent": 17.37,
    "gtt_used_bytes": 1143558144,
    "gtt_total_bytes": 25001775104,
    "gtt_free_bytes": 23858216960,
    "gtt_used_percent": 4.57,
    "cpu_usage_percent": 0.6,
    "cpu_temperature_celsius": 51,
    "temperature_celsius": 49,
    "power_watts": 9.0,
    "fclk": {
      "supported": true,
      "configured_mode": "auto",
      "performance_level": "auto",
      "active_index": 0,
      "active_frequency_mhz": 400,
      "states": [
        {"index": 0, "frequency_mhz": 400, "active": true},
        {"index": 7, "frequency_mhz": 2000, "active": false}
      ],
      "last_update": "2026-10-19T14:30:00Z"
    },
    "last_update": "2026-10-19T14:30:00Z"
  },
  "nvme": {
    "enabled": true,
    "last_update": "2026-10-19T14:30:00Z",
    "devices": [
      {
        "device": "/dev/nvme0",
        "model": "WD_BLACK SN850X 2000GB",
        "serial": "23202F801634",
        "firmware": "620361WD",
        "source": "nvme",
        "critical_warning": 0,
        "percentage_used": 7,
        "available_spare": 100,
        "available_spare_threshold": 10,
        "media_errors": 0,
        "error_log_entries": 0,
        "temperature_celsius": 49,
        "data_written_bytes": 120000000000000,
        "power_on_hours": 500,
        "unsafe_shutdowns": 4,
        "health": "ok",
        "issues": [],
        "last_update": "2026-10-19T14:30:00Z"
      }
    ]
  },
  "system_info": {
    "kernel_version": "6.12.1-cachyos-x86_64",
    "os_name": "CachyOS",
    "os_version": "1.0",
    "cpu_model": "AMD Ryzen AI 7 350 w/ Radeon 860M",
    "cpu_count": 16,
    "total_ram_bytes": 50010562560,
    "daemon_version": "1.12.0"
  }
}
```

Notes:

- `mode` is the selected ACPI platform profile, `performance` by default and
  configurable as `balanced`.
- `tunable_mode` is the internal gate: `performance` or `powersave`. It only
  selects the secondary tunables (ASPM and USB/audio power management). The
  governor remains pinned to `powersave`.
- `health` mirrors the `/healthz` payload exactly (overall status, monitor
  state, power sample age, metrics persistence) and is elided from the example
  for brevity.
- Optional blocks are omitted from the example above. `smartd` is added when
  SMART monitoring is enabled; `gpu` when GPU monitoring is enabled; `nvme` when
  NVMe polling is enabled; `llm` when LLM accounting is enabled (the block
  matches `GET /llm/stats`); `npu` when NPU monitoring is enabled (always with
  `present`, telemetry filled only while a device is available); `fan` when fan
  control is enabled (mode, commanded duty, sensors, current RPM); `network`
  when network auditing is enabled (the default); `led` is always present and
  starts in `off` mode.
- `gpu.cpu_temperature_celsius` is the CPU die temperature from `k10temp`;
  the field is omitted when no `k10temp` sensor is available.
  `gpu.temperature_celsius` is the GPU edge temperature.
- `gpu.fclk` carries the configured mode, fixed index when applicable, observed
  performance level, active DPM state and frequency, available numeric states,
  startup `pending` flag, `retrying` while a failed change or restore cannot be
  confirmed and is still being reconciled, and `last_error`. `active_frequency_mhz` is also populated
  for an active deep-sleep `S:` entry, where `active_index` is omitted.
  `supported` is false when the GPU does not expose both FCLK sysfs files.
- `power.current.estimated_total_watts` includes peripheral estimates and VRM
  correction. `cor_watt` is a subset of `pkg_watt` and is not added again.
- `memory.used_bytes = total - available`; `free_bytes` is literal `MemFree`.
- `gtt_*` values are bytes, like the VRAM values. Home Assistant renders RAM,
  VRAM and GTT in GiB.
- `nvme.devices[].health` is `ok`, `warning` or `critical`; `issues` explains
  which threshold was crossed. The block is present when NVMe polling is
  enabled.
- `config` mirrors the sanitized file-backed configuration. `server.jwt_secret`
  is always empty in this response. `restart_required` indicates saved changes
  that still need a daemon restart.
- SMART alerts are sticky: they include `id`, `severity`, `first_seen`,
  `last_seen` and `count`, and are persisted across daemon restarts.

## `POST /mode`

Applies the active or idle secondary tunables. Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"mode":"performance"}' \
  http://localhost:8080/mode
```

Allowed modes: `performance`, `powersave`. Response:

```json
{
  "message": "Mode set successfully",
  "mode": "performance",
  "tunable_mode": "performance"
}
```

`mode` is the selected platform profile; `tunable_mode` echoes the requested
secondary tunable setting. `500` is returned if `powerprofilesctl` fails; the
mode is not committed in that case.

## `POST /activity`

Resets the idle timer without changing the mode. Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8080/activity
```

```json
{"message": "Activity triggered, idle timer reset"}
```

## `GET /smartd/stats`

Returns SMART alerts when `smartd.enabled` is true; otherwise `404`.
Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/smartd/stats
```

```json
{
  "alerts": [
    {
      "id": "/dev/sda|selftest",
      "device": "/dev/sda",
      "fail_type": "selftest",
      "severity": "critical",
      "message": "FAILED SMART self-test",
      "raw": "Device: /dev/sda, FAILED SMART self-test",
      "first_seen": "2026-10-19T14:00:00Z",
      "last_seen": "2026-10-19T14:30:00Z",
      "count": 3,
      "timestamp": "2026-10-19T14:30:00Z"
    }
  ],
  "last_check": "2026-10-19T14:30:00Z",
  "notify_service": "notify.mobile_app_phone"
}
```

Alerts are de-duplicated per device/category, keep a first/last seen timestamp
and count, and stay visible for `smartd.alert_retention` (default 7 days). They
are persisted to `smartd.state_file`.

## `GET /llm/stats`

Returns LLM request accounting when `llm.enabled` is true; otherwise `404`.
Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/llm/stats
```

```json
{
  "enabled": true,
  "since": "2026-10-21T00:00:00Z",
  "total": {
    "count": 120,
    "total_duration_secs": 3600.5,
    "total_energy_kwh": 0.12,
    "total_cost": 0.0372,
    "endpoints": {"/v1/chat/completions": 120},
    "first_request": "2026-10-21T00:00:00Z",
    "last_request": "2026-10-21T14:30:00Z"
  },
  "by_ip": {
    "192.168.1.50": {"count": 100, "total_duration_secs": 3000.0}
  },
  "by_group": {
    "home": {"count": 100, "total_duration_secs": 3000.0}
  },
  "ungrouped": {"count": 0},
  "days": [
    {"date": "2026-10-21", "total": 70, "total_energy_kwh": 0.07, "total_cost": 0.021, "by_ip": {}, "by_group": {}}
  ],
  "today": {
    "date": "2026-10-21",
    "total": 70,
    "total_energy_kwh": 0.07,
    "total_cost": 0.021,
    "by_ip": {"192.168.1.50": 50, "10.8.0.42": 20},
    "by_group": {"home": 50, "vpn": 20}
  },
  "currency": "EUR",
  "price_per_kwh": 0.30,
  "last_request": "2026-10-21T14:30:00Z"
}
```

The same block is part of `GET /status`. Day keys are UTC dates taken from the
timestamp in each access log line. See
[LLM Request Accounting](llm.md) for the setup and the semantics.

## `GET /nvme/stats`

Returns the direct NVMe health poll results when NVMe monitoring is enabled;
otherwise `404`. Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/nvme/stats
```

The payload matches the `nvme` block shown in `GET /status`.

## `GET /npu/stats`

Returns the latest AMD XDNA NPU snapshot when NPU monitoring is enabled;
otherwise `404`. Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/npu/stats
```

The payload matches the `npu` block shown in `GET /status`. See
[AMD XDNA NPU Monitoring](npu.md) for every field.

## `POST /npu/power-mode`

Switches the NPU power mode. Requires auth, is rate limited, and needs the
daemon to run as root because the kernel restricts the ioctl.

```bash
curl -X POST http://localhost:8080/npu/power-mode \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"mode":"high"}'
```

Accepted values are `default`, `low`, `medium`, `high` and `turbo`.

## `GET /fan/stats`

Returns the fan controller snapshot when fan control is enabled; otherwise
`404`. Requires auth.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/fan/stats
```

The payload matches the `fan` block shown in `GET /status`. See
[EC Fan Control](fan.md) for the fields and the curve.

## `POST /fan/mode`

Switches between the EC curve and the daemon curve. Requires auth and is rate
limited.

```bash
curl -X POST http://localhost:8080/fan/mode \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"mode":"curve"}'
```

Accepted values are `auto` and `curve`. Setting `auto` calls
`framework_tool --autofanctrl` before returning.

## `GET /network/stats`

Returns the local listening-port and firewall inventory when network auditing is
enabled; otherwise `404`. Requires auth.

```json
{
  "enabled": true,
  "listening": [
    {
      "protocol": "tcp",
      "address": "0.0.0.0",
      "port": 22,
      "pid": 4242,
      "process": "sshd",
      "unit": "ssh.service"
    },
    {
      "protocol": "tcp",
      "address": "127.0.0.1",
      "port": 18081,
      "pid": 4343,
      "process": "docker-proxy",
      "container": "llama",
      "container_id": "0123456789ab",
      "runtime": "docker"
    }
  ],
  "firewall": {
    "backend": "nftables",
    "rules": 4,
    "allowed": [
      {"protocol": "tcp", "ports": "22", "chain": "input"},
      {"protocol": "udp", "ports": "53-54", "chain": "input"}
    ]
  },
  "last_update": "2026-11-21T12:00:00Z"
}
```

Listening TCP sockets and unconnected UDP sockets are read from procfs. The
socket inode is mapped to the owning PID; systemd units come from cgroups.
Docker/Podman names are resolved through the local runtime Unix socket, either
from the container cgroup or from its published port mapping. Unknown owners
keep only the fields that could be determined.

`firewall.backend` is `waiting`, `nftables`, `iptables`, `firewalld`,
`unsupported` or `error`. `allowed` contains only accepting rules with an explicit destination
port; `ports` is a single port, a comma-separated list or a range. `rules` is
the number of parsed firewall rules. No active network scan is performed.

## `GET /led/stats`

Returns the RGB keyboard controller state. Requires auth.

```json
{
  "mode": "rainbow",
  "supported": true,
  "driver": "cros-ec",
  "frame": 3,
  "frame_interval_ms": 50,
  "last_update": "2026-11-22T12:00:00Z"
}
```

`mode` is `off`, `white` or `rainbow`. `frame` is the current rainbow frame;
`last_error` describes a failed `framework_tool` write. `driver` is the working
EC driver after a fallback. A failed default-driver write is retried with
`--driver cros-ec`; the mode is committed only after a successful write.
`monitors.led` in `/healthz` reports `disabled`, `unsupported`, `waiting`, `ok`
or `error`.

## `POST /led/mode`

Selects the keyboard effect. Requires auth and is rate limited.

```bash
curl -X POST http://localhost:8080/led/mode \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"mode":"rainbow"}'
```

Accepted values are `off`, `white` and `rainbow`. White is a static inspection mode; rainbow interpolates RGB values between the eight palette colors so movement is smooth rather than stepped. Off performs no startup
writes and shutdown turns the LEDs off. A missing `framework_tool` returns 400.

## `POST /gpu/fclk-mode`

Selects automatic, highest or a fixed Data Fabric clock state. Requires auth and
is rate limited.

```bash
curl -X POST http://localhost:8080/gpu/fclk-mode \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"mode":"fixed","state":7}'
```

Response:

```json
{"mode":"fixed","state":7}
```

Accepted modes are `auto`, `highest` and `fixed`. `state` is required only for
`fixed` and must be a non-negative DPM index currently present in
`pp_dpm_fclk`; `state: 0` is valid. The daemon writes the limits and polls the
sysfs read-back for up to two seconds before saving `gpu.fclk_mode` and
`gpu.fclk_index`. The `*` marker reports the measured FCLK, so an accepted
write whose clock is still transitioning is saved as `retrying` rather than
reported as a failed request. A rejected write, missing state, unsupported GPU
or disabled GPU monitor returns `400` and leaves the configuration unchanged; a
missing GPU monitor returns `404`.

## `GET /config`

Returns the sanitized file-backed daemon configuration. Requires auth.
`server.jwt_secret` is never returned. This is the same block embedded in
`/status`.

```json
{
  "config": {
    "server": {"address": "localhost", "port": 8080, "jwt_secret": "", "idle_timeout": "5m"},
    "power": {"platform_profile": "performance"},
    "led": {"mode": "rainbow", "frame_interval": "50ms"},
    "network_audit": {"enabled": true, "poll_interval": "30s"}
  },
  "restart_required": false
}
```

## `PUT /config`

Accepts a partial configuration update, validates the merged result, applies
hot-reloadable fields and writes the configuration file atomically. Requires
auth.

```bash
curl -X PUT http://localhost:8080/config \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"power":{"platform_profile":"balanced"},"led":{"mode":"white"}}'
```

The response contains the full sanitized configuration; the example is
abbreviated:

```json
{
  "config": {"power": {"platform_profile": "balanced"}},
  "restart_required": false
}
```

`server.jwt_secret`, `server.address` and `server.port` are read-only through
this API. The platform profile, fan mode, LED mode and GPU FCLK selection
(`gpu.fclk_mode` plus `gpu.fclk_index`) are applied live. Switching to `auto` or
`highest` clears any stored index, so a later `fixed` change must name a state.
Other changes are persisted and report `restart_required: true`.

## `POST /daemon/restart`

Requests a graceful daemon restart after saving configuration. Requires auth.

```json
{"message": "Restarting daemon"}
```

Returns `202`; the daemon exits gracefully and the shipped systemd unit starts
it again. If no restart hook is configured, returns `501`.

## Errors

| Status | Meaning |
|---|---|
| `400` | Invalid JSON, an unsupported mode, invalid configuration, or a change the daemon cannot perform. A disabled monitor returns `404`. |
| `401` | Missing/invalid token, wrong scheme, or `authorized=false`. |
| `404` | Unknown path or optional monitor disabled. |
| `405` | Wrong HTTP method. |
| `429` | Rate limit exceeded. |
| `500` | Power profile command failed. Details are logged server-side only. |
| `501` | Daemon restart is not available. |
