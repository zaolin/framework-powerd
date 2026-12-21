"""Select platform for Framework Power Daemon."""
from homeassistant.components.select import SelectEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.entity import EntityCategory
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .const import DOMAIN, FAN_MODES, LED_MODES, NPU_POWER_MODES
from .entity import FrameworkEntity

TUNABLE_MODES = ["performance", "powersave"]


async def async_setup_entry(
    hass: HomeAssistant,
    entry: ConfigEntry,
    async_add_entities: AddEntitiesCallback,
) -> None:
    """Set up the select platform."""
    coordinator = hass.data[DOMAIN][entry.entry_id]
    async_add_entities(
        [
            FrameworkPowerTunableModeSelect(coordinator),
            FrameworkPowerNpuPowerModeSelect(coordinator),
            FrameworkPowerFanModeSelect(coordinator),
            FrameworkPowerLedModeSelect(coordinator),
            FrameworkPowerGpuFclkModeSelect(coordinator),
            FrameworkPowerPlatformProfileSelect(coordinator),
        ]
    )


class FrameworkPowerTunableModeSelect(FrameworkEntity, SelectEntity):
    """Select the daemon's performance/powersave tunables."""

    _attr_name = "Power Tunable Mode"
    _attr_unique_id = "tunable_mode_select"
    _attr_options = TUNABLE_MODES
    _attr_icon = "mdi:tune"

    @property
    def current_option(self):
        data = self.coordinator.data or {}
        if "tunable_mode" in data:
            mode = data.get("tunable_mode")
            return mode if mode in self._attr_options else None
        legacy = data.get("mode")
        return legacy if legacy in self._attr_options else None

    async def async_select_option(self, option: str) -> None:
        await self.coordinator.async_set_mode(option)


class FrameworkPowerNpuPowerModeSelect(FrameworkEntity, SelectEntity):
    """Select the AMD XDNA NPU power mode."""

    device_key = "npu"
    device_name = "NPU"
    device_model = "AMD XDNA NPU"
    _attr_name = "Power Mode"
    _attr_unique_id = "npu_power_mode_select"
    _attr_options = NPU_POWER_MODES
    _attr_icon = "mdi:expansion-card"

    @property
    def _npu(self):
        return (self.coordinator.data or {}).get("npu") or {}

    @property
    def available(self):
        return bool(self._npu.get("present"))

    @property
    def current_option(self):
        mode = self._npu.get("power_mode")
        return mode if mode in self._attr_options else None

    async def async_select_option(self, option: str) -> None:
        await self.coordinator.async_set_npu_power_mode(option)


class FrameworkPowerFanModeSelect(FrameworkEntity, SelectEntity):
    """Select between the EC fan curve and the daemon curve."""

    device_key = "fan"
    device_name = "Fan"
    device_model = "EC fan"
    _attr_name = "Mode"
    _attr_unique_id = "fan_mode_select"
    _attr_options = FAN_MODES
    _attr_icon = "mdi:fan"

    @property
    def _fan(self):
        return (self.coordinator.data or {}).get("fan") or {}

    @property
    def available(self):
        return (
            self.coordinator.last_update_success
            and bool(self._fan.get("enabled"))
            and bool(self._fan.get("supported", True))
        )

    @property
    def current_option(self):
        mode = self._fan.get("mode")
        return mode if mode in self._attr_options else None

    async def async_select_option(self, option: str) -> None:
        await self.coordinator.async_set_fan_mode(option)


class FrameworkPowerLedModeSelect(FrameworkEntity, SelectEntity):
    """Select the RGB keyboard effect."""

    device_key = "led"
    device_name = "LED"
    device_model = "RGB keyboard"
    _attr_name = "Mode"
    _attr_unique_id = "led_mode_select"
    _attr_options = LED_MODES
    _attr_icon = "mdi:led-strip"

    @property
    def _led(self):
        return (self.coordinator.data or {}).get("led") or {}

    @property
    def available(self):
        return (
            self.coordinator.last_update_success
            and "led" in (self.coordinator.data or {})
            and bool(self._led.get("supported"))
        )

    @property
    def current_option(self):
        mode = self._led.get("mode")
        return mode if mode in self._attr_options else None

    async def async_select_option(self, option: str) -> None:
        await self.coordinator.async_set_led_mode(option)


class FrameworkPowerGpuFclkModeSelect(FrameworkEntity, SelectEntity):
    """Select auto, the highest FCLK state or one specific DPM state."""

    device_key = "gpu"
    device_name = "GPU"
    device_model = "AMD GPU"
    _attr_name = "FCLK Mode"
    _attr_unique_id = "gpu_fclk_mode_select"
    _attr_icon = "mdi:memory"

    @property
    def _fclk(self):
        return ((self.coordinator.data or {}).get("gpu") or {}).get("fclk") or {}

    def _option_map(self):
        options = {"auto": ("auto", None)}
        if not self._fclk.get("supported"):
            return options

        states = {}
        for state in self._fclk.get("states") or []:
            index = state.get("index")
            frequency = state.get("frequency_mhz")
            if (
                isinstance(index, int)
                and not isinstance(index, bool)
                and index >= 0
                and isinstance(frequency, int)
                and not isinstance(frequency, bool)
                and frequency >= 0
            ):
                states[index] = frequency
        if not states:
            return options

        highest_index = max(states)
        options[f"highest ({states[highest_index]} MHz)"] = ("highest", None)
        for index in sorted(states):
            options[f"state {index} ({states[index]} MHz)"] = ("fixed", index)
        return options

    @property
    def available(self):
        return (
            self.coordinator.last_update_success
            and "gpu" in (self.coordinator.data or {})
            and bool(self._fclk.get("supported"))
        )

    @property
    def options(self):
        return list(self._option_map())

    @property
    def current_option(self):
        mode = self._fclk.get("configured_mode")
        configured_index = self._fclk.get("configured_index")
        for label, (candidate_mode, index) in self._option_map().items():
            if mode != candidate_mode:
                continue
            if mode != "fixed" or configured_index == index:
                return label
        return None

    async def async_select_option(self, option: str) -> None:
        action = self._option_map().get(option)
        if action is None:
            raise HomeAssistantError(f"Unsupported FCLK option: {option}")
        mode, index = action
        await self.coordinator.async_set_gpu_fclk_mode(mode, index)


class FrameworkPowerPlatformProfileSelect(FrameworkEntity, SelectEntity):
    """Select the persisted ACPI platform profile."""

    _attr_name = "Platform Profile"
    _attr_unique_id = "platform_profile_select"
    _attr_options = ["performance", "balanced"]
    _attr_entity_category = EntityCategory.CONFIG
    _attr_icon = "mdi:speedometer"

    @property
    def _config(self):
        return (self.coordinator.data or {}).get("config") or {}

    @property
    def available(self):
        return self.coordinator.last_update_success and bool(self._config)

    @property
    def current_option(self):
        profile = (self._config.get("power") or {}).get("platform_profile")
        return profile if profile in self._attr_options else None

    async def async_select_option(self, option: str) -> None:
        await self.coordinator.async_update_config(
            {"power": {"platform_profile": option}}
        )
