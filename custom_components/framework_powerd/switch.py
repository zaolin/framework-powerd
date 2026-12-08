"""Switch platform for persisted daemon toggles."""

from homeassistant.components.switch import SwitchEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity import EntityCategory
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .const import DOMAIN
from .entity import FrameworkEntity

CONFIG_SWITCHES = [
    {
        "key": "smartd_enabled",
        "name": "Monitoring",
        "section": "smartd",
        "field": "enabled",
        "device_key": "smartd",
        "device_name": "SMART",
        "device_model": "SMART monitor",
        "icon": "mdi:harddisk",
    },
    {
        "key": "nvme_enabled",
        "name": "Polling",
        "section": "nvme",
        "field": "enabled",
        "device_key": "storage",
        "device_name": "Storage",
        "device_model": "NVMe monitor",
        "icon": "mdi:harddisk",
    },
    {
        "key": "gpu_enabled",
        "name": "Monitoring",
        "section": "gpu",
        "field": "enabled",
        "device_key": "gpu",
        "device_name": "GPU",
        "device_model": "AMD GPU",
        "icon": "mdi:expansion-card",
    },
    {
        "key": "npu_enabled",
        "name": "Monitoring",
        "section": "npu",
        "field": "enabled",
        "device_key": "npu",
        "device_name": "NPU",
        "device_model": "AMD XDNA NPU",
        "icon": "mdi:expansion-card",
    },
    {
        "key": "fan_enabled",
        "name": "Control",
        "section": "fan",
        "field": "enabled",
        "device_key": "fan",
        "device_name": "Fan",
        "device_model": "EC fan",
        "icon": "mdi:fan",
    },
    {
        "key": "network_enabled",
        "name": "Monitoring",
        "section": "network_audit",
        "field": "enabled",
        "device_key": "network",
        "device_name": "Network",
        "device_model": "Network audit",
        "icon": "mdi:lan",
    },
    {
        "key": "llm_enabled",
        "name": "Accounting",
        "section": "llm",
        "field": "enabled",
        "device_key": "llm",
        "device_name": "LLM",
        "device_model": "LLM accounting",
        "icon": "mdi:message-processing",
    },
    {
        "key": "metrics_enabled",
        "name": "Persist Metrics",
        "section": "metrics",
        "field": "persist",
        "device_key": "",
        "device_name": "Framework Power Daemon",
        "device_model": "Power Daemon",
        "icon": "mdi:content-save",
    },
]


async def async_setup_entry(
    hass: HomeAssistant,
    entry: ConfigEntry,
    async_add_entities: AddEntitiesCallback,
) -> None:
    """Set up persisted configuration switches."""
    coordinator = hass.data[DOMAIN][entry.entry_id]
    async_add_entities(
        [
            FrameworkConfigSwitch(coordinator, **descriptor)
            for descriptor in CONFIG_SWITCHES
        ]
    )


class FrameworkConfigSwitch(FrameworkEntity, SwitchEntity):
    """A boolean configuration field persisted in the daemon."""

    _attr_entity_category = EntityCategory.CONFIG

    def __init__(
        self,
        coordinator,
        *,
        key,
        name,
        section,
        field,
        device_key="",
        device_name="Framework Power Daemon",
        device_model="Power Daemon",
        icon=None,
    ):
        super().__init__(coordinator)
        self._section = section
        self._field = field
        self._attr_name = name
        self._attr_unique_id = f"config_{key}"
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
    def is_on(self):
        return bool((self._config.get(self._section) or {}).get(self._field))

    @property
    def extra_state_attributes(self):
        return {
            "restart_required": bool(
                (self.coordinator.data or {}).get("restart_required", False)
            )
        }

    async def async_turn_on(self, **kwargs) -> None:
        await self.coordinator.async_update_config({self._section: {self._field: True}})

    async def async_turn_off(self, **kwargs) -> None:
        await self.coordinator.async_update_config(
            {self._section: {self._field: False}}
        )
