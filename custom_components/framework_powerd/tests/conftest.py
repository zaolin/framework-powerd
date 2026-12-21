"""Pytest configuration for Framework Power Daemon tests."""

import sys
from pathlib import Path

# Add the repository root so tests can import custom_components.* even when
# pytest is launched through its console script.
sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

import pytest
from unittest.mock import MagicMock


@pytest.fixture
def mock_coordinator():
    """Return a MagicMock coordinator pre-loaded with representative data.

    The shape mirrors the /status JSON the Go daemon emits,
    so sensor/binary_sensor entity tests can read .data without a live HA setup.
    """
    coord = MagicMock()
    coord.host = "localhost"
    coord.port = 8080
    coord.notify_service = "notify.mobile_phone"
    coord.base_url = "http://localhost:8080"
    coord.headers = {}
    coord.data = {
        "mode": "performance",
        "restart_required": False,
        "config": {
            "server": {
                "address": "localhost",
                "port": 8080,
                "jwt_secret": "",
                "idle_timeout": "5m",
            },
            "power": {"platform_profile": "performance"},
            "smartd": {
                "enabled": True,
                "service_unit": "smartd.service",
                "notify_service": "",
                "alert_retention": "168h",
                "state_file": "/var/lib/framework-powerd/alerts.json",
            },
            "nvme": {
                "enabled": True,
                "poll_interval": "15m",
                "warn_percentage_used": 80,
                "crit_percentage_used": 90,
                "warn_available_spare": 10,
                "warn_temperature_c": 70,
                "crit_temperature_c": 80,
                "warn_err_log_entries": 1,
                "crit_err_log_entries": 10,
                "max_media_errors": 0,
            },
            "gpu": {
                "enabled": True,
                "poll_interval": "5s",
                "fclk_mode": "auto",
            },
            "npu": {"enabled": True, "poll_interval": "15s", "device": ""},
            "fan": {
                "enabled": True,
                "mode": "curve",
                "min_duty_percent": 50,
                "start_temp_c": 75,
                "full_temp_c": 90,
                "critical_temp_c": 90,
                "board_critical_temp_c": 85,
                "hysteresis_c": 3,
                "fall_step_percent": 3,
                "poll_interval": "5s",
            },
            "led": {"mode": "rainbow", "frame_interval": "50ms"},
            "metrics": {
                "persist": True,
                "state_file": "/var/lib/framework-powerd/metrics.json",
                "save_interval": "5m",
            },
            "llm": {
                "enabled": True,
                "access_log": "/var/log/caddy/llm-access.log",
                "ignore_local_ip": True,
                "exclude_ips": [],
                "groups": [{"name": "home", "cidrs": ["192.168.0.0/16"]}],
                "counted_paths": ["/v1/chat/completions"],
                "history_days": 30,
                "state_file": "/var/lib/framework-powerd/llm.json",
                "save_interval": "1m",
            },
            "pricing": {"energy_price_per_kwh": 0.30, "currency": "EUR"},
            "peripherals": {"vrm_loss_percent": 7, "fan_idle_rpm": 2000},
            "network_audit": {"enabled": True, "poll_interval": "30s"},
        },
        "tunable_mode": "powersave",
        "is_idle": False,
        "seconds_until_idle": 300,
        "is_game_running": False,
        "is_game_paused": False,
        "is_remote_play": False,
        "game_pid": 0,
        "uptime_seconds": 1234.0,
        "power": {
            "current": {
                "pkg_watt": 12.5,
                "cor_watt": 3.2,
                "ram_watt": 1.1,
                "estimated_total_watts": 18.2,
                "peripheral_watts": 3.5,
            },
            "energy_24h_kwh": 0.5,
            "energy_7d_kwh": 3.5,
            "lifetime_energy_kwh": 42.125,
        },
        "network_devices": [],
        "network": {
            "enabled": True,
            "listening": [
                {
                    "protocol": "tcp",
                    "address": "0.0.0.0",
                    "port": 22,
                    "pid": 4242,
                    "process": "sshd",
                    "unit": "ssh.service",
                },
                {
                    "protocol": "tcp",
                    "address": "127.0.0.1",
                    "port": 18081,
                    "pid": 4343,
                    "process": "docker-proxy",
                    "container": "llama",
                    "container_id": "0123456789ab",
                    "runtime": "docker",
                },
                {
                    "protocol": "udp",
                    "address": "0.0.0.0",
                    "port": 53,
                    "pid": 4243,
                    "process": "systemd-resolve",
                    "unit": "systemd-resolved.service",
                },
            ],
            "firewall": {
                "backend": "nftables",
                "rules": 4,
                "allowed": [
                    {"protocol": "tcp", "ports": "22", "chain": "input"},
                    {"protocol": "tcp", "ports": "18081", "chain": "input"},
                ],
            },
            "last_update": "2026-01-01T12:00:00Z",
        },
        "led": {
            "mode": "rainbow",
            "supported": True,
            "frame": 3,
            "frame_interval_ms": 250,
            "last_update": "2026-01-01T12:00:00Z",
        },
        "memory": {
            "total_bytes": 48838284 * 1024,
            "free_bytes": 8 * 1024**3,
            "available_bytes": 20 * 1024**3,
            "used_bytes": 48838284 * 1024 - 20 * 1024**3,
            "used_percent": (48838284 * 1024 - 20 * 1024**3) / (48838284 * 1024) * 100,
        },
        "smartd": {
            "alerts": [
                {
                    "id": "/dev/sda|selftest",
                    "device": "/dev/sda",
                    "fail_type": "selftest",
                    "severity": "critical",
                    "message": "FAILED SMART self-test",
                    "raw": "Device: /dev/sda, FAILED SMART self-test",
                    "first_seen": "2026-01-01T00:00:00Z",
                    "last_seen": "2026-01-01T00:00:00Z",
                    "count": 1,
                    "timestamp": "2026-01-01T00:00:00Z",
                },
            ],
            "last_check": "2026-01-01T00:00:00Z",
            "notify_service": "notify.mobile_phone",
        },
        "nvme": {
            "enabled": True,
            "last_update": "2026-01-01T00:00:00Z",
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
                    "data_written_bytes": 120 * 1000**4,
                    "power_on_hours": 500,
                    "unsafe_shutdowns": 4,
                    "health": "ok",
                    "issues": [],
                    "last_update": "2026-01-01T00:00:00Z",
                }
            ],
        },
        "health": {
            "status": "ok",
            "version": "1.9.0",
            "uptime_seconds": 1234.0,
            "is_idle": False,
            "power_sample_age_seconds": 1.0,
            "memory_used_percent": 57.1,
            "monitors": {
                "turbostat": "ok",
                "smartd": True,
                "nvme": "ok",
                "llm": "ok",
                "npu": "ok",
                "gpu": True,
                "network": "ok",
                "led": "ok",
            },
            "metrics_state": {
                "enabled": True,
                "state_file": "/var/lib/framework-powerd/metrics.json",
                "last_saved_at": "2026-01-01T00:00:00Z",
            },
        },
        "system_info": {
            "kernel_version": "6.12.1-cachyos-x86_64",
            "os_name": "CachyOS",
            "os_version": "1.0",
            "cpu_model": "AMD Ryzen AI 7 350 w/ Radeon 860M",
            "cpu_count": 16,
            "total_ram_bytes": 48838284 * 1024,
            "daemon_version": "1.9.0",
        },
        "llm": {
            "enabled": True,
            "since": "2026-01-01T00:00:00Z",
            "total": {
                "count": 120,
                "total_duration_secs": 3600.5,
                "total_energy_kwh": 0.12,
                "total_cost": 0.0372,
                "endpoints": {"/v1/chat/completions": 120},
                "first_request": "2026-01-01T00:00:00Z",
                "last_request": "2026-01-01T12:00:00Z",
            },
            "by_ip": {
                "192.168.1.50": {
                    "count": 100,
                    "total_duration_secs": 3000.0,
                    "total_energy_kwh": 0.1,
                    "total_cost": 0.031,
                    "endpoints": {"/v1/chat/completions": 100},
                    "first_request": "2026-01-01T00:00:00Z",
                    "last_request": "2026-01-01T12:00:00Z",
                },
                "10.8.0.42": {
                    "count": 20,
                    "total_duration_secs": 600.5,
                    "total_energy_kwh": 0.02,
                    "total_cost": 0.0062,
                    "endpoints": {"/v1/chat/completions": 20},
                    "first_request": "2026-01-01T00:00:00Z",
                    "last_request": "2026-01-01T12:00:00Z",
                },
            },
            "by_group": {
                "home": {
                    "count": 100,
                    "total_duration_secs": 3000.0,
                    "total_energy_kwh": 0.1,
                    "total_cost": 0.031,
                    "endpoints": {"/v1/chat/completions": 100},
                    "first_request": "2026-01-01T00:00:00Z",
                    "last_request": "2026-01-01T12:00:00Z",
                },
                "vpn": {
                    "count": 20,
                    "total_duration_secs": 600.5,
                    "total_energy_kwh": 0.02,
                    "total_cost": 0.0062,
                    "endpoints": {"/v1/chat/completions": 20},
                    "first_request": "2026-01-01T00:00:00Z",
                    "last_request": "2026-01-01T12:00:00Z",
                },
            },
            "ungrouped": {
                "count": 0,
                "total_duration_secs": 0,
                "total_energy_kwh": 0,
                "total_cost": 0,
                "endpoints": {},
                "first_request": "2026-01-01T00:00:00Z",
                "last_request": "2026-01-01T00:00:00Z",
            },
            "days": [
                {
                    "date": "2026-01-01",
                    "total": 50,
                    "by_ip": {"192.168.1.50": 50},
                    "by_group": {"home": 50},
                },
                {
                    "date": "2026-01-02",
                    "total": 70,
                    "by_ip": {"192.168.1.50": 70},
                    "by_group": {"home": 70},
                },
            ],
            "today": {
                "date": "2026-01-02",
                "total": 70,
                "total_energy_kwh": 0.07,
                "total_cost": 0.021,
                "by_ip": {"192.168.1.50": 50, "10.8.0.42": 20},
                "by_group": {"home": 50, "vpn": 20},
            },
            "currency": "EUR",
            "price_per_kwh": 0.30,
            "last_request": "2026-01-01T12:00:00Z",
        },
        "gpu": {
            "vram_used_bytes": 2984828928,
            "vram_total_bytes": 17179869184,
            "vram_free_bytes": 17179869184 - 2984828928,
            "vram_used_percent": 2984828928 / 17179869184 * 100,
            "gtt_used_bytes": 1143558144,
            "gtt_total_bytes": 25001775104,
            "gtt_free_bytes": 25001775104 - 1143558144,
            "gtt_used_percent": 1143558144 / 25001775104 * 100,
            "cpu_usage_percent": 0.6,
            "cpu_temperature_celsius": 51,
            "temperature_celsius": 49,
            "power_watts": 9.0,
            "fclk": {
                "supported": True,
                "configured_mode": "auto",
                "performance_level": "auto",
                "active_index": 0,
                "active_frequency_mhz": 400,
                "states": [
                    {
                        "index": 0,
                        "frequency_mhz": 400,
                        "active": True,
                    },
                    {
                        "index": 7,
                        "frequency_mhz": 2000,
                        "active": False,
                    },
                ],
                "pending": False,
                "last_error": "",
                "last_update": "2026-01-01T00:00:00Z",
            },
        },
        "npu": {
            "present": True,
            "device": "/dev/accel/accel0",
            "pci_address": "0000:c2:00.1",
            "vbnv": "RyzenAI-npu6",
            "device_type": "kmq",
            "firmware_version": "1.0.0.63",
            "revision": "0x20",
            "power_state": "D3hot",
            "power_mode": "default",
            "power_watts": 2.5,
            "column_utilization": [10, 20, 30, 40, 0, 0],
            "column_utilization_avg": 16.7,
            "column_utilization_max": 40,
            "mp_npu_clock_mhz": 1204,
            "h_clock_mhz": 1711,
            "npu_clk_max_mhz": 1800,
            "tops_current": 56,
            "tops_max": 58,
            "tasks_current": 1,
            "tasks_max": 16,
            "contexts": [
                {
                    "context_id": 1,
                    "start_column": 0,
                    "num_columns": 4,
                    "pid": 4242,
                    "command_submissions": 10,
                    "command_completions": 10,
                    "migrations": 0,
                    "preemptions": 0,
                    "errors": 0,
                }
            ],
            "last_update": "2026-01-01T00:00:00Z",
        },
        "fan": {
            "enabled": True,
            "supported": True,
            "mode": "curve",
            "duty_percent": 50,
            "sensors": {
                "cpu_celsius": 72.0,
                "cpu_ec_celsius": 68.0,
                "board_celsius": 54.0,
                "gpu_celsius": 70.0,
                "nvme_celsius": 47.0,
                "fan_rpm": 1148,
                "max_celsius": 72.0,
            },
            "last_update": "2026-01-01T00:00:00Z",
        },
    }
    return coord


@pytest.fixture
def mock_entry():
    """Return a MagicMock config entry mirroring what config_flow creates.

    Used by TestConfigFlow.test_notify_service_saved_in_entry to assert the
    notify_service field is persisted in the entry data.
    """
    entry = MagicMock()
    entry.data = {
        "name": "Framework Power",
        "host": "localhost",
        "port": 8080,
        "token": None,
        "notify_service": "notify.mobile_phone",
    }
    return entry
