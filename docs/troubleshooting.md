# Troubleshooting

Start with:

```bash
curl http://localhost:8080/healthz
journalctl -u framework-powerd -f
```

`/healthz` reports `status`, the last power sample age, optional monitor state
and the metrics persistence status.

## Startup fails with "Dependencies missing"

The daemon requires `powerprofilesctl`:

```bash
# Debian/Ubuntu
sudo apt install power-profiles-daemon
# Arch/CachyOS
sudo pacman -S power-profiles-daemon
```

`turbostat`, `scxctl` and `iw` are optional. `powerprofilesctl` remains required.

## CPU power and energy stay at zero

- Install `turbostat` (`linux-tools` / `linux-cpupower`).
- The daemon must run as root or have MSR access; the shipped unit uses root.
- Check `/healthz`: `monitors.turbostat` should be `ok` after the first sample.
  `waiting` means no sample yet; `stale` means the last sample is older than
  15 seconds.
- Look for `turbostat stopped ...` / `restarting in ...` in the logs. The
  supervisor retries with backoff.

## Idle detection never triggers

- The daemon needs read access to `/dev/input/event*` and `/dev/input/js*`.
  Running as root (as in the unit) is the simplest fix.
- If running as a normal user, add the user to the `input` group and re-login.
- The timer starts when the daemon starts. Wait for `server.idle_timeout`
  before expecting the idle state.
- Check `seconds_until_idle` in `/status`. A value that never approaches zero
  means input events are still arriving (for example a drifting joystick). The
  built-in deadzone filters small axis noise.

## A game stays paused after stopping the daemon

The daemon resumes the paused process tree on graceful shutdown. If the process
was killed with `SIGKILL` or the machine lost power, the game may remain stopped.
Resume it manually with:

```bash
kill -CONT <pid>
```

## Home Assistant cannot connect

- Verify the daemon is reachable from the HA host:
  `curl http://<daemon-ip>:8080/healthz`.
- If the daemon binds to `localhost`, HA on another machine cannot reach it.
  Set `server.address` to `0.0.0.0` (and firewall the port) or run HA on the same
  host.
- A `401` means the JWT is missing, expired or signed with a different secret.
  Generate a fresh token with `framework-powerd token --jwt-secret=...`.
- `--disable-auth` is only safe when the API is bound to localhost.

## RAM/VRAM/GTT sensors are missing

- Update the daemon first; the new fields (`memory`, derived GPU values) must be
  present in `/status`.
- GPU sensors require `gpu.enabled: true` and a readable AMD sysfs path. Check
  `/sys/class/drm/card*/device/mem_info_vram_used`.
- The integration creates the sensors on the first update that contains the
  corresponding block. Reload the integration if needed.

## Metrics persistence errors

`/healthz` shows `metrics_state.last_error` and `last_saved_at`.

- Default path: `/var/lib/framework-powerd/metrics.json`.
- The systemd unit creates the directory via `StateDirectory=framework-powerd`.
- When running manually as a non-root user, point `metrics.state_file` to a
  writable path or set `"persist": false`.
- A corrupt state file is logged and ignored; the daemon starts with a fresh
  buffer. The next save overwrites it.

## framework-powerd is not started after boot

If the journal shows an ordering cycle like:

```text
multi-user.target: Found ordering cycle: framework-powerd.service/start after
power-profiles-daemon.service/start
multi-user.target: Job framework-powerd.service/start deleted to break ordering cycle
```

the unit is ordered after `power-profiles-daemon.service`. PPD is itself ordered
after `multi-user.target`, while a unit wanted by `multi-user.target` is ordered
before it, so the two orderings form a cycle.

Update to the current unit from `configs/systemd/framework-powerd.service`. It
keeps `Wants=power-profiles-daemon.service` but does not use
`After=power-profiles-daemon.service`; the daemon applies its initial state
just after `READY=1` and retries while PPD starts. Do not add the `After=` line
back. After replacing the unit, reload systemd and restart the service:

```bash
sudo systemctl daemon-reload
sudo systemctl restart framework-powerd
```

## systemd restarts the service repeatedly

- Check `journalctl -u framework-powerd`.
- The unit uses `Type=notify`. If startup takes longer than `TimeoutStartSec`
  (90 seconds by default), systemd kills it before `READY=1`. Check slow
  configuration, monitor initialization and listener binding; the initial
  power profile runs after `READY=1` and does not count against this timeout.
  `WatchdogSec=30s` only starts after `READY=1`.
- `RestartSec=5s` and `StartLimitBurst=5` prevent tight restart loops; after the
  limit, systemd stops trying. Fix the underlying error and run
  `systemctl reset-failed framework-powerd`.
- If you use a custom unit, make sure `ProtectKernelTunables` stays **off**; the
  daemon writes `/sys` tunables.

## SMART alerts do not appear

- `smartd.enabled` must be true.
- smartd must log to journald and use the configured `service_unit` (default
  `smartd.service`).
- Check the journal: `journalctl -u smartd.service`.
- Alerts are sticky and persisted to `smartd.state_file`; check
  `/smartd/stats` and `/healthz`.
- If smartd logged a failure before the daemon started, the direct NVMe poll
  still catches current health, but journal-only events from the past are not
  replayed.

## NVMe health is unavailable or zero

- Install `nvme-cli` (preferred) or `smartmontools`:
  ```bash
  sudo apt install nvme-cli smartmontools
  # or: sudo pacman -S nvme-cli smartmontools
  ```
- The daemon must run as root to read NVMe SMART data. The shipped unit does.
- Verify manually:
  ```bash
  sudo nvme smart-log --output-format=json /dev/nvme0
  sudo smartctl --json=o -a /dev/nvme0
  ```
- Check `/healthz` → `monitors.nvme` and `/status.nvme`; `last_error` explains
  a failed poll.
- If neither tool is installed, NVMe polling is disabled and smartd journal
  detection remains active.

## NVMe warnings or notifications are too noisy / too quiet

Tune the `nvme` section:

- `warn_percentage_used` / `crit_percentage_used` — wear thresholds.
- `warn_available_spare` — spare capacity warning.
- `warn_temperature_c` / `crit_temperature_c` — temperature.
- `warn_err_log_entries` / `crit_err_log_entries` — error-log growth.
- `max_media_errors` — allowed media errors before critical.

Notifications are deduplicated per alert key and severity with a six-hour
cooldown. A persistent warning re-notifies after the cooldown; an escalation
from warning to critical notifies immediately.

## Storage notifications do not arrive

- The integration creates a persistent notification and calls `notify_service`
  when set.
- In Home Assistant, verify the service exists under Developer Tools → Actions
  and use its full name, e.g. `notify.mobile_app_phone`.
- The Storage Health binary sensor is on when any SMART alert or NVMe device is
  warning/critical. You can build your own automation from it.
- Check Home Assistant logs for `Could not call notify.*`.

## GTT sensors show MiB instead of GiB

Check the entity registry override:

**Settings → Devices & Services → Entities → search “GTT Used” → gear → Unit
of measurement** — clear the old `MiB` override or select `GiB`. Repeat for
`GTT Total` and `GTT Free`. The integration already reports GiB.

## Daemon Health is degraded / Storage Status is not ok

- `Daemon Health` mirrors `/healthz`. Its attributes show turbostat, NVMe and
  metrics persistence state.
- `Storage Status` (on the Storage device) is `error` when the last poll
  failed; check `last_error`. Common causes: `nvme`/`smartctl` missing, no
  access to `/dev/nvme*`, or the device is not visible inside a container.
- It is `no_devices` when polling works but no controllers were discovered.
- It is `disabled` only when `nvme.enabled` is false. A missing `nvme` and
  `smartctl` pair reports `error` with `last_error` set.
- The per-device NVMe sensors are only created when at least one device is
  discovered.

## Caddy will not start and every proxied site is down

Caddy loads all sites from a single configuration, so one bad site block aborts
the whole load. Every site on the host goes down, not just the broken one. The
unit exits with status 1, and `Restart=on-abnormal` does not restart it, so it
stays down until it is started again.

Find the cause:

```bash
journalctl -u caddy --no-pager -n 40
```

A common error is an address collision:

```
loading new config: http app module: start: listening on :18080:
listen tcp :18080: bind: address already in use
```

Check who currently owns the port, then move one of the two:

```bash
ss -ltnp | grep 18080
```

For a reverse-proxy site the listen port and the upstream port must be
different. A site that proxies to its own listen port is both a loop and a
collision. See [LLM Request Accounting](llm.md#setup) for the port layout used
by the LLM snippet.

After fixing the config, validate and restart:

```bash
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl restart caddy
```

`caddy validate` can print `HTTP request failed ... validation complete` for a
`reverse_proxy` health check even when the configuration is valid. That message
is produced in validation mode and is not the reason a start fails.

## API returns 429

`/mode`, `/activity`, `/npu/power-mode` and `/fan/mode` are limited to
1 request/second with a burst of 5 per client IP. Wait and retry. This is
intentional protection for the control plane.

## Debug logging

```bash
framework-powerd serve --debug
```

Or add `--debug` to `ExecStart` in a drop-in unit. Debug mode logs device
hotplug, input activity and failed optional `iw` power-save changes. Other
sysfs write failures are logged unconditionally.

## NPU sensors are missing or show zero

`monitors.npu` in `/healthz` tells you which case applies. `absent` means no
`amdxdna` device was found; check `lspci -nn | grep 17f0` and
`ls /sys/class/accel`. `error` means the device node could not be queried or its
sysfs entry could not be read.
Zero power and utilization are normal while nothing runs on the NPU: models
served through ROCm use the iGPU, not the NPU. See
[AMD XDNA NPU Monitoring](npu.md).

## Fan speed does not change

`monitors.fan` in `/healthz` shows the controller state. `unsupported` means
`framework_tool` is missing or not in the unit's `PATH`, or the daemon is not
running as root. `error` means either the sensors could not be read or a duty
change was rejected; after two read failures the daemon tries to return the fan
to the EC, but a failed `--autofanctrl` is retried on the next poll. To reset
manual control by hand, run `framework_tool --autofanctrl`. See
[EC Fan Control](fan.md).

## Network audit shows no firewall rules or container names

- Network auditing is enabled by default. If it was explicitly disabled with
  `network_audit.enabled: false`, the `/network/stats` endpoint returns 404 and
  no Network entities are created.
- A firewall backend of `unsupported` means none of `nft`, `iptables` and
  `firewall-cmd` was found in the unit's `PATH`. Port inventory still works.
  Install one of them to add rule reporting.
- A backend of `error` means the detected tool could not read the ruleset. Run
  `nft --json list ruleset` or `iptables -S` as root and compare the error.
- Missing Docker/Podman names mean the runtime Unix socket is unavailable or
  the container exited. The daemon uses `/run/docker.sock` and
  `/run/podman/podman.sock`; the shipped unit runs as root. The container ID
  remains visible even when the name cannot be resolved.
- A missing process or systemd unit means the socket owner exited between
  reading `/proc/net` and `/proc/<pid>/fd`, or procfs access was denied. The
  port and address remain in the inventory.

## LED animation does not start

- Off is the default mode; select `white` or `rainbow` through Home Assistant or
  `POST /led/mode`.
- `monitors.led` of `unsupported` means `framework_tool` is missing from the
  unit's `PATH`. Install it and restart the daemon.
- `monitors.led` of `error` means the write failed. The daemon must run as root;
  `framework_tool` can also fail when the machine has no RGB keyboard. Failed
  default-driver writes are retried with `--driver cros-ec`; a failed mode change
  keeps the previous mode and reports `error`.
- Static white and off write once on the mode change. Rainbow interpolates RGB
  values and writes the next frame every `led.frame_interval` (default 50 ms). A
  failed frame is retried on the next interval.
