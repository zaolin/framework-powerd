# Architecture

`framework-powerd` is a single Go binary with a small Home Assistant companion
integration. The daemon owns the power state machine; the integration is a
read-mostly API client with a small control surface (mode select, idle reset,
services).

## Components

| Package | Responsibility |
|---|---|
| `internal/monitor` | Raw input watching, joystick deadzones, hotplug via fsnotify, idle timer. |
| `internal/detector` | Steam game detection and Steam Remote Play virtual devices. |
| `internal/power` | Power profile pinning, tunables, process pauser, turbostat, energy aggregation, metrics persistence. |
| `internal/gpu` | AMD GPU sysfs metrics (VRAM/GTT/temperature/power), CPU usage, CPU die temperature and FCLK mode control. |
| `internal/nvme` | Direct NVMe SMART polling (`nvme smart-log` / `smartctl`) and threshold evaluation. |
| `internal/smartd` | smartd journald alerts, sticky alert state and persistence. |
| `internal/llm` | Caddy access-log tailing, per-IP/group request accounting, energy and cost estimates. |
| `internal/npu` | AMD XDNA accel telemetry, context table and power-mode ioctl. |
| `internal/fan` | EC fan sensors, duty curve, hysteresis and `framework_tool` control. |
| `internal/netaudit` | procfs port inventory, process/systemd/container mapping, firewall rules. |
| `internal/led` | RGB keyboard modes, rainbow animation and `framework_tool --rgbkbd` writes. |
| `internal/peripherals` | USB/NVMe/fan/Wi-Fi/Ethernet power estimation. |
| `internal/api` | HTTP control plane, JWT, rate limiting, `/healthz`. |
| `internal/config` | JSON configuration, validation and the writable config store/API sync. |
| `internal/persist` | Atomic JSON file writes. |
| `internal/sysinfo` | Static system info and dynamic `/proc/meminfo` readings. |
| `cmd/framework-powerd` | CLI, startup order, signal handling, systemd notify. |

## Runtime flow

```mermaid
flowchart TD
    subgraph Control["Control path"]
        Input["Raw input + hotplug"]
        Steam["Steam detector"]
        Remote["Remote Play detector"]
        API["HTTP API"]
    end

    Reconciler{"Reconciler"}

    Input -->|"activity"| Reconciler
    Steam -->|"game PID"| Reconciler
    Remote -->|"virtual devices"| Reconciler
    API -->|"/mode, /activity"| Reconciler

    Reconciler -->|"powerprofilesctl"| PPD["power-profiles-daemon"]
    Reconciler -->|"ASPM / USB / audio"| Sysfs["/sys"]
    Reconciler -->|"SIGSTOP / SIGCONT"| Pauser["Game process tree"]

    subgraph Telemetry["Telemetry and status"]
        Turbo["turbostat supervisor"]
        GPU["GPU monitor"]
        SMART["smartd monitor"]
        NVMe["NVMe monitor"]
        Mem["memory collector"]
        LLM["LLM access-log tailer"]
        NPU["NPU accel monitor"]
        Fan["EC fan controller"]
        Net["Network audit monitor"]
        LED["RGB keyboard controller"]
    end

    Turbo --> PowerMon["Power monitor"]
    PowerMon --> Metrics[("metrics.json")]
    PowerMon --> Status["/status + /healthz"]
    GPU --> Status
    SMART --> Alerts[("alerts.json")]
    SMART --> Status
    NVMe --> Status
    NVMe --> Alerts
    Mem --> Status
    CaddyLog[("caddy access log")] --> LLM
    LLM --> Status
    AccelDev[("/dev/accel/accel0")] --> NPU
    NPU --> Status
    Fan -->|"fansetduty / autofanctrl"| EC["Embedded controller"]
    Fan --> Status
    ProcNet[("/proc/net")] --> Net
    Net --> Status
    LED -->|"framework_tool --rgbkbd"| Keyboard["Keyboard LEDs"]
    LED --> Status
    API --> ConfigStore[("config.json")]
    API --> Status
    Status --> HA["Home Assistant integration\n(GPU/NPU/Fan/LLM/NVMe sub-devices)"]
    HA -->|"select / button / services"| API
```

The `Reconciler` is `updatePowerState` in `cmd/framework-powerd/main.go`. Idle,
remote-play and Steam callbacks take a mutex, so they cannot interleave mode
changes or pause/resume operations. API mode requests go through the power
manager's own lock; they are not serialized with a reconciliation, so a manual
`POST /mode` can land between two state transitions.

The API exposes `/status` (including a `health` block and `tunable_mode`),
`/healthz`, `/mode`, `/activity`, `/smartd/stats`, `/nvme/stats`, `/llm/stats`,
`/npu/stats`, `/fan/stats`, `/network/stats`, `/led/stats` and `/config`, plus
`POST /npu/power-mode`, `POST /fan/mode`, `POST /gpu/fclk-mode`,
`POST /led/mode` and `POST /daemon/restart`. The Home Assistant integration polls
`/status`, creates notifications from SMART/NVMe warnings, and can call `/mode`,
`/activity`, `/npu/power-mode`, `/fan/mode` and `/gpu/fclk-mode` through its
selects, button and services.
Entities are grouped into sub-devices under the daemon device; see
[Home Assistant entities](home_assistant.md).

## State machine

Priority:

1. Remote Play **and** a game running → never idle, apply active tunables.
2. Idle → apply idle tunables, pause the game process tree.
3. Active with game or Remote Play → performance tunables, resume the game.
4. Active desktop → default active tunables, resume the game.

The ACPI platform profile (`performance` by default, configurable as `balanced`),
EPP `balance_performance` and governor `powersave` are pinned and re-asserted;
they do not flip with idle. Only the secondary tunables (PCIe ASPM, USB/audio
power management) change. GPU DPM stays on `auto` unless the opt-in FCLK
selection pins one state.

## Monitor lifecycle

- **Idle monitor** watches `/dev/input/event*` and `js*`, plus fsnotify hotplug.
  It fires edge callbacks only when the idle flag changes.
- **Steam detector** polls every 5 seconds. On startup it detects an existing
  game so a daemon restart does not leave a paused game behind.
- **turbostat supervisor** restarts the process with exponential backoff
  (1 s → 30 s). A missing binary disables CPU power monitoring permanently. A
  restart resets the energy clock so the outage is not charged to an hour.
- **GPU monitor** polls sysfs every `gpu.poll_interval` (default 5 s) and derives
  VRAM/GTT free bytes and usage percentages. It also reads the FCLK table and
  active DPM state. A configured `highest` or `fixed` selection is first applied
  30 seconds after startup, retried on failed writes, and repaired on later polls
  if it drifts. `auto` is observed without startup writes. Writes change only the
  performance level and `pp_dpm_fclk`, and poll read-back for up to two seconds
  because the active marker tracks the measured clock and can lag the accepted
  limit. Rejected writes restore the previous state. An accepted target that is
  still inactive stays pending, keeps health degraded and is retried on every
  poll until read-back confirms it.
- **SMART monitor** follows `smartd.service` in the journal, classifies failures
  and risk attributes, de-duplicates per device/category and persists sticky
  alerts to `alerts.json`. Journal failures are retried with backoff.
- **NVMe monitor** polls `nvme smart-log --output-format=json` (or `smartctl
  --json=o -a`) every `nvme.poll_interval` (default 15 min). It evaluates wear,
  available spare, media errors, error-log growth and temperature against
  configurable thresholds.
- **LLM monitor** tails the Caddy JSON access log, keeps only `counted_paths`,
  attributes each request to an IP group, integrates the daemon's power draw
  over the request duration and persists daily aggregates to `llm.json`.
- **NPU monitor** queries the accel device every `npu.poll_interval` (default
  15 s). Each query resumes the device briefly. If no device is present, the
  monitor keeps watching instead of failing.
- **Fan controller** reads the EC sensors every `fan.poll_interval` (default
  5 s) and applies the duty curve with hysteresis and a fall step. The daemon
  returns the fan to the EC on graceful shutdown; the systemd `ExecStopPost`
  hook covers crashes and watchdog kills.
- **LED controller** writes static white/off states on mode changes and
  interpolates RGB values between the rainbow palette colors every
  `led.frame_interval` (default 50 ms). Shutdown turns the LEDs off. Missing
  `framework_tool` is unsupported, not a daemon failure.
- **Network audit** inventories listening sockets and local firewall rules every
  `network_audit.poll_interval` (default 30 s). Socket inodes map to PIDs,
  systemd units and Docker/Podman containers; firewall backend detection prefers
  nftables and falls back to iptables or firewalld. It performs no active scan.

## Energy aggregation

Raw turbostat samples are integrated over the real elapsed time (capped at
60 seconds per sample). The monitor keeps a 168-slot ring (7 days) plus a
monotonic lifetime counter.

The ring, index, last-hour timestamp and lifetime counter are written to
`metrics.json`:

- on every hour boundary,
- every `metrics.save_interval` (default 5 minutes),
- on graceful shutdown.

Writes are atomic: temp file → `fsync` → `rename` → directory `fsync`. On load
the ring is rotated forward by the whole hours the daemon was down, and missed
slots are zeroed. State older than seven days is discarded.

## Alert persistence

SMART alerts are stored in `alerts.json` with `first_seen`, `last_seen`, a
repeat count and a severity. Alerts are keyed by device and category, so a
health failure does not overwrite a wear warning. The journal reader starts at
the tail; the direct NVMe poll covers drives that were already unhealthy before
the daemon started.

## Startup and shutdown

Startup order:

1. Load and validate config, apply explicit CLI overrides.
2. Validate external tools.
3. Start the idle, Remote Play and Steam detectors.
4. Start the power monitor, which restores the metrics ring and starts
   turbostat and the persistence loop; restore persisted SMART alerts.
5. Start network audit and the optional SMART, NVMe, LLM, GPU and NPU monitors.
   The NPU monitor keeps watching for the device if it is not present yet.
6. Bind the HTTP listener, then start the fan controller and LED animation
   loop, send systemd `READY=1` and start watchdog pings. The fan starts only after a successful
   bind, because a failed bind exits via `log.Fatalf` and would otherwise leave
   a manual duty behind.
7. After `READY=1`, apply the initial state with retries while
   `power-profiles-daemon` finishes starting. PPD is ordered after
   `multi-user.target`, so this unit must not wait for it before becoming
   ready. Each attempt runs the normal reconciler, which re-evaluates the
   current idle/activity state; the reconciler lock is held for that call,
   including the profile switch, but not while the retry sleeps. Any committed
   tunable mode stops the retries.

Shutdown order:

1. Receive `SIGTERM`/`SIGINT`, send systemd `STOPPING=1`.
2. Wait for the initial-state retry loop to stop.
3. Stop the fan controller and return the fan to the EC.
4. Stop the LED animation and turn the keyboard off.
5. Stop the power monitor and flush the final metrics snapshot.
6. Stop the SMART monitor and flush persisted alerts.
7. Stop the LLM poller and persistence loop, then flush `llm.json`.
8. Stop the network audit poller.
9. Close the HTTP server with a 5-second grace period.
10. Resume any paused game process tree before exiting.

The systemd unit also runs `framework_tool --autofanctrl` as `ExecStopPost`, so
a crash or watchdog kill returns the fan even when this order cannot run.

## Security boundary

The API is a control plane: it can switch power tunables, pause/resume
processes, change the NPU power mode and take over EC fan control. Authentication
is fail-closed unless `--disable-auth` is passed. The systemd unit binds to
localhost by default and runs with a hardened profile; see
[Security](security.md).
