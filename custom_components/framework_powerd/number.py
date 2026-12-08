"""Number platform for Framework Power Daemon."""
from datetime import timedelta
import logging
import re

from homeassistant.components.number import (
    NumberEntity,
    NumberMode,
    RestoreNumber,
)
from homeassistant.config_entries import ConfigEntry
from homeassistant.const import UnitOfTime
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity import EntityCategory
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .const import DOMAIN
from .entity import FrameworkEntity

_LOGGER = logging.getLogger(__name__)

async def async_setup_entry(
    hass: HomeAssistant,
    entry: ConfigEntry,
    async_add_entities: AddEntitiesCallback,
) -> None:
    """Set up the number platform."""
    coordinator = hass.data[DOMAIN][entry.entry_id]
    entities = [FrameworkPowerPollingInterval(coordinator)]
    for descriptor in CONFIG_NUMBERS:
        entities.append(FrameworkConfigNumber(coordinator, **descriptor))
    async_add_entities(entities)


CONFIG_NUMBERS = [
    {
        "key": "idle_timeout",
        "name": "Idle Timeout",
        "section": "server",
        "field": "idle_timeout",
        "duration": "s",
        "unit": "s",
        "minimum": 1,
        "maximum": 86400,
        "step": 1,
        "icon": "mdi:timer-outline",
    },
    {
        "key": "gpu_poll_interval",
        "name": "Poll Interval",
        "section": "gpu",
        "field": "poll_interval",
        "duration": "s",
        "unit": "s",
        "minimum": 1,
        "maximum": 3600,
        "step": 1,
        "device_key": "gpu",
        "device_name": "GPU",
        "device_model": "AMD GPU",
        "icon": "mdi:timer-sync-outline",
    },
    {
        "key": "npu_poll_interval",
        "name": "Poll Interval",
        "section": "npu",
        "field": "poll_interval",
        "duration": "s",
        "unit": "s",
        "minimum": 1,
        "maximum": 3600,
        "step": 1,
        "device_key": "npu",
        "device_name": "NPU",
        "device_model": "AMD XDNA NPU",
        "icon": "mdi:timer-sync-outline",
    },
    {
        "key": "fan_start_temp",
        "name": "Start Temperature",
        "section": "fan",
        "field": "start_temp_c",
        "minimum": 0,
        "maximum": 125,
        "step": 1,
        "unit": "°C",
        "device_key": "fan",
        "device_name": "Fan",
        "device_model": "EC fan",
        "icon": "mdi:thermometer-chevron-up",
    },
    {
        "key": "fan_full_temp",
        "name": "Full Speed Temperature",
        "section": "fan",
        "field": "full_temp_c",
        "minimum": 0,
        "maximum": 125,
        "step": 1,
        "unit": "°C",
        "device_key": "fan",
        "device_name": "Fan",
        "device_model": "EC fan",
        "icon": "mdi:thermometer-high",
    },
    {
        "key": "fan_hysteresis",
        "name": "Hysteresis",
        "section": "fan",
        "field": "hysteresis_c",
        "minimum": 0,
        "maximum": 30,
        "step": 1,
        "unit": "°C",
        "device_key": "fan",
        "device_name": "Fan",
        "device_model": "EC fan",
        "icon": "mdi:thermometer-lines",
    },
    {
        "key": "led_frame_interval",
        "name": "Frame Interval",
        "section": "led",
        "field": "frame_interval",
        "duration": "ms",
        "minimum": 25,
        "maximum": 5000,
        "step": 5,
        "unit": "ms",
        "device_key": "led",
        "device_name": "LED",
        "device_model": "RGB keyboard",
        "icon": "mdi:speedometer",
    },
    {
        "key": "network_poll_interval",
        "name": "Poll Interval",
        "section": "network_audit",
        "field": "poll_interval",
        "duration": "s",
        "unit": "s",
        "minimum": 1,
        "maximum": 3600,
        "step": 1,
        "device_key": "network",
        "device_name": "Network",
        "device_model": "Network audit",
        "icon": "mdi:timer-sync-outline",
    },
    {
        "key": "nvme_poll_interval",
        "name": "Poll Interval",
        "section": "nvme",
        "field": "poll_interval",
        "duration": "s",
        "unit": "s",
        "minimum": 1,
        "maximum": 86400,
        "step": 1,
        "device_key": "storage",
        "device_name": "Storage",
        "device_model": "NVMe monitor",
        "icon": "mdi:timer-sync-outline",
    },
    {
        "key": "nvme_warn_temperature",
        "name": "Warning Temperature",
        "section": "nvme",
        "field": "warn_temperature_c",
        "minimum": 1,
        "maximum": 125,
        "step": 1,
        "unit": "°C",
        "device_key": "storage",
        "device_name": "Storage",
        "device_model": "NVMe monitor",
        "icon": "mdi:thermometer-alert",
    },
    {
        "key": "nvme_crit_temperature",
        "name": "Critical Temperature",
        "section": "nvme",
        "field": "crit_temperature_c",
        "minimum": 1,
        "maximum": 125,
        "step": 1,
        "unit": "°C",
        "device_key": "storage",
        "device_name": "Storage",
        "device_model": "NVMe monitor",
        "icon": "mdi:thermometer-alert",
    },
]


def _duration_seconds(value):
    if not isinstance(value, str):
        return 0.0
    total = 0.0
    for number, unit in re.findall(r"(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)", value):
        factor = {"ns": 1e-9, "us": 1e-6, "µs": 1e-6, "ms": 1e-3, "s": 1, "m": 60, "h": 3600}[unit]
        total += float(number) * factor
    return total


class FrameworkConfigNumber(FrameworkEntity, NumberEntity):
    """Persisted daemon setting with the restart requirement as an attribute."""

    _attr_entity_category = EntityCategory.CONFIG
    _attr_mode = NumberMode.BOX

    def __init__(
        self,
        coordinator,
        *,
        key,
        name,
        section,
        field,
        minimum,
        maximum,
        step,
        duration=None,
        unit=None,
        icon=None,
        device_key="",
        device_name="Framework Power Daemon",
        device_model="Power Daemon",
    ):
        super().__init__(coordinator)
        self._section = section
        self._field = field
        self._duration = duration
        self._attr_name = name
        self._attr_unique_id = f"config_{key}"
        self._attr_native_min_value = minimum
        self._attr_native_max_value = maximum
        self._attr_native_step = step
        self._attr_native_unit_of_measurement = unit
        self._attr_icon = icon
        self.device_key = device_key
        self.device_name = device_name
        self.device_model = device_model

    @property
    def _config(self):
        return (self.coordinator.data or {}).get("config") or {}

    @property
    def available(self):
        return self.coordinator.last_update_success and bool(self._config)

    @property
    def native_value(self):
        value = (self._config.get(self._section) or {}).get(self._field)
        if self._duration:
            seconds = _duration_seconds(value)
            return seconds * 1000 if self._duration == "ms" else seconds
        return value

    @property
    def extra_state_attributes(self):
        return {
            "restart_required": bool(
                (self.coordinator.data or {}).get("restart_required", False)
            )
        }

    async def async_set_native_value(self, value: float) -> None:
        if self._duration:
            number = int(value) if float(value).is_integer() else value
            value = f"{number:g}{self._duration}"
        await self.coordinator.async_update_config(
            {self._section: {self._field: value}}
        )


class FrameworkPowerPollingInterval(FrameworkEntity, RestoreNumber):
    """Number entity to configure the polling interval."""
    
    _attr_name = "Polling Interval"
    _attr_unique_id = "polling_interval"
    _attr_entity_category = EntityCategory.CONFIG
    _attr_native_min_value = 1
    _attr_native_max_value = 600
    _attr_native_step = 1
    _attr_native_unit_of_measurement = UnitOfTime.SECONDS
    _attr_mode = NumberMode.BOX
    _attr_icon = "mdi:timer-cog"

    def __init__(self, coordinator):
        """Initialize the entity."""
        super().__init__(coordinator)
        self._attr_native_value = coordinator.update_interval.total_seconds()

    async def async_added_to_hass(self) -> None:
        """Handle entity which will be added."""
        await super().async_added_to_hass()
        last_state = await self.async_get_last_number_data()
        if last_state and last_state.native_value is not None:
            new_interval = last_state.native_value
            self._attr_native_value = new_interval
            self.coordinator.update_interval = timedelta(seconds=new_interval)
            _LOGGER.debug(f"Restored polling interval: {new_interval}s")

    async def async_set_native_value(self, value: float) -> None:
        """Update the current value."""
        self._attr_native_value = value
        self.coordinator.update_interval = timedelta(seconds=value)
        self.async_write_ha_state()
        _LOGGER.info(f"Set polling interval to: {value}s")
