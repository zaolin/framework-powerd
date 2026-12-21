"""Tests for GPU FCLK control entities and coordinator requests."""

import asyncio
from unittest.mock import AsyncMock, MagicMock, patch

import pytest


def _select(mock_coordinator):
    from custom_components.framework_powerd.select import (
        FrameworkPowerGpuFclkModeSelect,
    )

    return FrameworkPowerGpuFclkModeSelect(mock_coordinator)


class TestGpuFclkModeSelect:
    def test_dynamic_options_include_all_states_with_mhz(self, mock_coordinator):
        entity = _select(mock_coordinator)
        assert entity.options == [
            "auto",
            "highest (2000 MHz)",
            "state 0 (400 MHz)",
            "state 7 (2000 MHz)",
        ]
        assert entity.current_option == "auto"

    def test_options_are_sorted_by_state_index(self, mock_coordinator):
        mock_coordinator.data["gpu"]["fclk"]["states"] = [
            {"index": 7, "frequency_mhz": 2000, "active": False},
            {"index": 0, "frequency_mhz": 400, "active": True},
        ]
        entity = _select(mock_coordinator)
        assert entity.options[2:] == [
            "state 0 (400 MHz)",
            "state 7 (2000 MHz)",
        ]

    def test_duplicate_frequencies_stay_distinct(self, mock_coordinator):
        mock_coordinator.data["gpu"]["fclk"]["states"] = [
            {"index": 0, "frequency_mhz": 1000, "active": False},
            {"index": 1, "frequency_mhz": 1000, "active": False},
        ]
        entity = _select(mock_coordinator)
        assert "state 0 (1000 MHz)" in entity.options
        assert "state 1 (1000 MHz)" in entity.options

    def test_current_option_highest_uses_current_top_frequency(self, mock_coordinator):
        mock_coordinator.data["gpu"]["fclk"]["configured_mode"] = "highest"
        entity = _select(mock_coordinator)
        assert entity.current_option == "highest (2000 MHz)"

        mock_coordinator.data["gpu"]["fclk"]["states"].append(
            {"index": 8, "frequency_mhz": 2200, "active": False}
        )
        assert entity.current_option == "highest (2200 MHz)"

    @pytest.mark.parametrize(
        ("index", "label"),
        [(0, "state 0 (400 MHz)"), (7, "state 7 (2000 MHz)")],
    )
    def test_current_option_fixed_state(self, mock_coordinator, index, label):
        fclk = mock_coordinator.data["gpu"]["fclk"]
        fclk["configured_mode"] = "fixed"
        fclk["configured_index"] = index
        assert _select(mock_coordinator).current_option == label

    def test_current_option_none_when_fixed_state_disappeared(self, mock_coordinator):
        fclk = mock_coordinator.data["gpu"]["fclk"]
        fclk["configured_mode"] = "fixed"
        fclk["configured_index"] = 9
        entity = _select(mock_coordinator)
        assert entity.available is True
        assert entity.current_option is None

    def test_unsupported_fclk_is_unavailable(self, mock_coordinator):
        mock_coordinator.data["gpu"]["fclk"]["supported"] = False
        entity = _select(mock_coordinator)
        assert entity.available is False
        assert entity.options == ["auto"]

    def test_missing_fclk_block_is_unavailable(self, mock_coordinator):
        del mock_coordinator.data["gpu"]["fclk"]
        entity = _select(mock_coordinator)
        assert entity.available is False
        assert entity.options == ["auto"]

    def test_coordinator_failure_is_unavailable(self, mock_coordinator):
        mock_coordinator.last_update_success = False
        assert _select(mock_coordinator).available is False

    def test_select_auto_calls_coordinator(self, mock_coordinator):
        mock_coordinator.async_set_gpu_fclk_mode = AsyncMock()
        asyncio.run(_select(mock_coordinator).async_select_option("auto"))
        mock_coordinator.async_set_gpu_fclk_mode.assert_awaited_once_with("auto", None)

    def test_select_highest_calls_coordinator(self, mock_coordinator):
        mock_coordinator.async_set_gpu_fclk_mode = AsyncMock()
        asyncio.run(_select(mock_coordinator).async_select_option("highest (2000 MHz)"))
        mock_coordinator.async_set_gpu_fclk_mode.assert_awaited_once_with(
            "highest", None
        )

    def test_select_fixed_zero_calls_coordinator(self, mock_coordinator):
        mock_coordinator.async_set_gpu_fclk_mode = AsyncMock()
        asyncio.run(_select(mock_coordinator).async_select_option("state 0 (400 MHz)"))
        mock_coordinator.async_set_gpu_fclk_mode.assert_awaited_once_with("fixed", 0)

    def test_select_stale_option_is_rejected_before_api(self, mock_coordinator):
        from homeassistant.exceptions import HomeAssistantError

        mock_coordinator.async_set_gpu_fclk_mode = AsyncMock()
        with pytest.raises(HomeAssistantError, match="Unsupported FCLK option"):
            asyncio.run(
                _select(mock_coordinator).async_select_option("state 9 (3000 MHz)")
            )
        mock_coordinator.async_set_gpu_fclk_mode.assert_not_awaited()

    def test_device_grouping_and_metadata(self, mock_coordinator):
        entity = _select(mock_coordinator)
        info = entity.device_info
        assert entity._attr_name == "FCLK Mode"
        assert entity._attr_unique_id == "gpu_fclk_mode_select"
        assert info["name"] == "GPU"
        assert ("framework_powerd", "localhost:8080:gpu") in info["identifiers"]
        assert info["via_device"] == ("framework_powerd", "localhost:8080")


class TestGpuFclkFrequencySensor:
    def test_active_frequency_and_attributes(self, mock_coordinator):
        from custom_components.framework_powerd.sensor import (
            GPUFCLKFrequencySensor,
        )

        sensor = GPUFCLKFrequencySensor(mock_coordinator)
        assert sensor.native_value == 400
        assert sensor._attr_name == "FCLK Frequency"
        assert sensor._attr_unique_id == "gpu_fclk_frequency"
        attrs = sensor.extra_state_attributes
        assert attrs["configured_mode"] == "auto"
        assert attrs["performance_level"] == "auto"
        assert attrs["active_index"] == 0
        assert attrs["active_frequency_mhz"] == 400
        assert len(attrs["states"]) == 2
        assert attrs["last_error"] == ""

    def test_reports_pending_and_error_separately(self, mock_coordinator):
        from custom_components.framework_powerd.sensor import (
            GPUFCLKFrequencySensor,
        )

        fclk = mock_coordinator.data["gpu"]["fclk"]
        fclk["configured_mode"] = "fixed"
        fclk["configured_index"] = 7
        fclk["pending"] = True
        fclk["retrying"] = True
        fclk["last_error"] = "SMU rejected state"
        attrs = GPUFCLKFrequencySensor(mock_coordinator).extra_state_attributes
        assert attrs["configured_index"] == 7
        assert attrs["pending"] is True
        assert attrs["retrying"] is True
        assert attrs["last_error"] == "SMU rejected state"

    def test_unsupported_is_unavailable(self, mock_coordinator):
        from custom_components.framework_powerd.sensor import (
            GPUFCLKFrequencySensor,
        )

        mock_coordinator.data["gpu"]["fclk"]["supported"] = False
        sensor = GPUFCLKFrequencySensor(mock_coordinator)
        assert sensor.available is False
        assert sensor.native_value is None

    def test_missing_block_is_unavailable(self, mock_coordinator):
        from custom_components.framework_powerd.sensor import (
            GPUFCLKFrequencySensor,
        )

        del mock_coordinator.data["gpu"]["fclk"]
        sensor = GPUFCLKFrequencySensor(mock_coordinator)
        assert sensor.available is False
        assert sensor.native_value is None

    def test_deep_sleep_frequency_without_active_index(self, mock_coordinator):
        from custom_components.framework_powerd.sensor import (
            GPUFCLKFrequencySensor,
        )

        fclk = mock_coordinator.data["gpu"]["fclk"]
        fclk.pop("active_index", None)
        fclk["active_frequency_mhz"] = 19
        sensor = GPUFCLKFrequencySensor(mock_coordinator)
        assert sensor.available is True
        assert sensor.native_value == 19
        attrs = sensor.extra_state_attributes
        assert attrs["active_index"] is None
        assert attrs["active_frequency_mhz"] == 19


class TestGpuFclkCoordinatorRequest:
    @staticmethod
    def _coordinator():
        from custom_components.framework_powerd import FrameworkPowerCoordinator

        with patch("homeassistant.helpers.frame.report_usage"):
            coordinator = FrameworkPowerCoordinator(
                MagicMock(), "localhost", 8080, "test-token", "notify.mobile_phone"
            )
        coordinator.async_request_refresh = AsyncMock()
        return coordinator

    @staticmethod
    def _session(captured, status=200):
        class FakeResponse:
            def __init__(self):
                self.status = status

            async def json(self):
                return {"mode": "highest"}

            async def text(self):
                return "SMU rejected state" if status != 200 else ""

            async def __aenter__(self):
                return self

            async def __aexit__(self, *args):
                return False

        class FakeSession:
            def __init__(self, *args, **kwargs):
                pass

            async def __aenter__(self):
                return self

            async def __aexit__(self, *args):
                return False

            def post(self, url, headers=None, json=None):
                captured["url"] = url
                captured["headers"] = headers
                captured["json"] = json
                return FakeResponse()

        return FakeSession

    @pytest.mark.parametrize(
        ("mode", "index", "expected"),
        [
            ("auto", None, {"mode": "auto"}),
            ("highest", None, {"mode": "highest"}),
            ("fixed", 0, {"mode": "fixed", "state": 0}),
            ("fixed", 7, {"mode": "fixed", "state": 7}),
        ],
    )
    def test_posts_selection(self, mode, index, expected):
        from custom_components.framework_powerd import FrameworkPowerCoordinator

        coordinator = self._coordinator()
        captured = {}
        with patch("aiohttp.ClientSession", self._session(captured)):
            asyncio.run(coordinator.async_set_gpu_fclk_mode(mode, index))

        assert captured["url"] == "http://localhost:8080/gpu/fclk-mode"
        assert captured["json"] == expected
        assert captured["headers"]["Authorization"] == "Bearer test-token"
        coordinator.async_request_refresh.assert_awaited_once()

    @pytest.mark.parametrize(
        ("mode", "index", "message"),
        [
            ("warp", None, "Unsupported FCLK mode"),
            ("fixed", None, "requires a non-negative state"),
            ("fixed", -1, "requires a non-negative state"),
            ("fixed", True, "requires a non-negative state"),
        ],
    )
    def test_rejects_invalid_selection_before_api(self, mode, index, message):
        from homeassistant.exceptions import HomeAssistantError

        coordinator = self._coordinator()
        with pytest.raises(HomeAssistantError, match=message):
            asyncio.run(coordinator.async_set_gpu_fclk_mode(mode, index))
        coordinator.async_request_refresh.assert_not_awaited()

    def test_daemon_failure_is_propagated_without_refresh(self):
        from homeassistant.exceptions import HomeAssistantError

        coordinator = self._coordinator()
        captured = {}
        with patch("aiohttp.ClientSession", self._session(captured, status=400)):
            with pytest.raises(HomeAssistantError, match="Daemon returned 400"):
                asyncio.run(coordinator.async_set_gpu_fclk_mode("fixed", 7))
        coordinator.async_request_refresh.assert_not_awaited()
