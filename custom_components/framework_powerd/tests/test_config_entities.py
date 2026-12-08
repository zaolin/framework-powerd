"""Tests for the persisted configuration entities."""

import asyncio
from unittest.mock import AsyncMock


def _number(mock_coordinator, key):
    from custom_components.framework_powerd.number import (
        CONFIG_NUMBERS,
        FrameworkConfigNumber,
    )

    descriptor = next(item for item in CONFIG_NUMBERS if item["key"] == key)
    return FrameworkConfigNumber(mock_coordinator, **descriptor)


class TestConfigNumbers:
    def test_idle_timeout(self, mock_coordinator):
        entity = _number(mock_coordinator, "idle_timeout")
        assert entity.native_value == 300
        assert entity.extra_state_attributes["restart_required"] is False

    def test_led_frame_interval_ms(self, mock_coordinator):
        entity = _number(mock_coordinator, "led_frame_interval")
        assert entity.native_value == 50

    def test_set_duration_persists(self, mock_coordinator):
        mock_coordinator.async_update_config = AsyncMock()
        entity = _number(mock_coordinator, "idle_timeout")
        asyncio.run(entity.async_set_native_value(600))
        mock_coordinator.async_update_config.assert_awaited_once_with(
            {"server": {"idle_timeout": "600s"}}
        )

    def test_set_led_interval_persists_ms(self, mock_coordinator):
        mock_coordinator.async_update_config = AsyncMock()
        entity = _number(mock_coordinator, "led_frame_interval")
        asyncio.run(entity.async_set_native_value(25))
        mock_coordinator.async_update_config.assert_awaited_once_with(
            {"led": {"frame_interval": "25ms"}}
        )


class TestConfigSwitches:
    def test_gpu_enabled(self, mock_coordinator):
        from custom_components.framework_powerd.switch import (
            CONFIG_SWITCHES,
            FrameworkConfigSwitch,
        )

        descriptor = next(
            item for item in CONFIG_SWITCHES if item["key"] == "gpu_enabled"
        )
        entity = FrameworkConfigSwitch(mock_coordinator, **descriptor)
        assert entity.is_on is True

    def test_turn_off_persists(self, mock_coordinator):
        from custom_components.framework_powerd.switch import (
            CONFIG_SWITCHES,
            FrameworkConfigSwitch,
        )

        descriptor = next(
            item for item in CONFIG_SWITCHES if item["key"] == "gpu_enabled"
        )
        entity = FrameworkConfigSwitch(mock_coordinator, **descriptor)
        mock_coordinator.async_update_config = AsyncMock()
        asyncio.run(entity.async_turn_off())
        mock_coordinator.async_update_config.assert_awaited_once_with(
            {"gpu": {"enabled": False}}
        )


class TestConfigRestartState:
    def test_restart_required_is_read_from_status(self, mock_coordinator):
        from custom_components.framework_powerd.number import (
            CONFIG_NUMBERS,
            FrameworkConfigNumber,
        )

        descriptor = next(
            item for item in CONFIG_NUMBERS if item["key"] == "idle_timeout"
        )
        mock_coordinator.data["restart_required"] = True
        entity = FrameworkConfigNumber(mock_coordinator, **descriptor)
        assert entity.extra_state_attributes["restart_required"] is True
