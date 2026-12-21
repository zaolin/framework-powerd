"""Sensor platform for Framework Power Daemon."""
import hashlib
import re

from homeassistant.components.sensor import (
    SensorDeviceClass,
    SensorEntity,
    SensorStateClass,
)
from homeassistant.config_entries import ConfigEntry
from homeassistant.const import (
    UnitOfFrequency,
    UnitOfInformation,
    UnitOfPower,
    UnitOfEnergy,
    UnitOfTime,
)
from homeassistant.core import HomeAssistant
from homeassistant.helpers.entity import EntityCategory
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .const import DOMAIN
from .entity import FrameworkEntity


async def async_setup_entry(
    hass: HomeAssistant,
    entry: ConfigEntry,
    async_add_entities: AddEntitiesCallback,
) -> None:
    """Set up the sensor platform."""
    coordinator = hass.data[DOMAIN][entry.entry_id]

    entities = [
        PowerModeSensor(coordinator),
        GamePIDSensor(coordinator),
        UptimeSensor(coordinator),
        # Power
        EstimatedTotalPowerSensor(coordinator),
        # Energy Sensors (kWh)
        EnergySensor(coordinator, "energy_24h_kwh", "Energy (24h)", "24h"),
        EnergySensor(coordinator, "energy_7d_kwh", "Energy (7 Days)", "7d"),
        LifetimeEnergySensor(coordinator),
        TunableModeSensor(coordinator),
        DaemonHealthSensor(coordinator),
        ConfigurationSensor(coordinator),
        NVMeStatusSensor(coordinator),
    ]

    def _memory_entities(coord):
        return [
            RAMUsedSensor(coord),
            RAMFreeSensor(coord),
            RAMAvailableSensor(coord),
            RAMUsageSensor(coord),
        ]

    def _gpu_entities(coord):
        return [
            GPUTemperatureSensor(coord),
            GPUPowerSensor(coord),
            GPUVRAMUsedSensor(coord),
            GPUVRAMTotalSensor(coord),
            GPUVRAMFreeSensor(coord),
            GPUVRAMUsageSensor(coord),
            GPUTTGUsedSensor(coord),
            GPUTTGTotalSensor(coord),
            GPUTTGFreeSensor(coord),
            GPUTTGUsageSensor(coord),
            GPUCPUUsageSensor(coord),
            GPUFCLKFrequencySensor(coord),
            CPUTemperatureSensor(coord),
        ]

    def _npu_entities(coord):
        return build_npu_entities(coord)

    def _fan_entities(coord):
        return build_fan_entities(coord)

    def _network_entities(coord):
        return build_network_entities(coord)

    _network_services_registered: set[str] = set()

    def _network_service_entities(coord):
        return build_network_service_entities(coord, _network_services_registered)

    def _led_entities(coord):
        return build_led_entities(coord)

    def _nvme_entities(coord):
        entities = []
        nvme = (coord.data or {}).get("nvme", {})
        for device in nvme.get("devices", []):
            name = device.get("device")
            if not name:
                continue
            entities.extend(cls(coord, name) for cls in NVME_SENSOR_CLASSES)
        return entities

    # LLM request accounting sensors. Group and client-IP entities appear as
    # sources show up, so the factory keeps running and emits only new ones.
    _llm_registered: set[tuple[str, str]] = set()

    def _llm_entities(coord):
        return build_llm_entities(coord, _llm_registered)

    # Add SMART sensors
    entities.append(SmartdAlertsSensor(coordinator))

    # Add per-device SMART sensors dynamically based on active alerts
    smartd_data = coordinator.data.get("smartd", {})
    for alert in smartd_data.get("alerts", []):
        device = alert.get("device")
        if device:
            entities.append(SmartdDeviceSensor(coordinator, device))

    # Add memory sensors (dynamic /status.memory)
    memory_data = coordinator.data.get("memory", {})
    if memory_data:
        entities.extend(_memory_entities(coordinator))

    # Add GPU sensors
    gpu_data = coordinator.data.get("gpu", {})
    if gpu_data:
        entities.extend(_gpu_entities(coordinator))

    # Add NVMe health sensors (one set per device)
    nvme_data = coordinator.data.get("nvme", {})
    if nvme_data.get("devices"):
        entities.extend(_nvme_entities(coordinator))

    # Add system info sensors (always present — static data from /status)
    sysinfo_data = coordinator.data.get("system_info", {})
    if sysinfo_data:
        entities.extend(
            [
                KernelVersionSensor(coordinator),
                OSSensor(coordinator),
                CPUModelSensor(coordinator),
                TotalRAMSensor(coordinator),
                DaemonVersionSensor(coordinator),
            ]
        )

    # Add the automatically discovered network inventory
    network_data = coordinator.data.get("network", {})
    if network_data:
        entities.extend(_network_entities(coordinator))
        entities.extend(_network_service_entities(coordinator))

    # Add the RGB keyboard controller state
    led_data = coordinator.data.get("led", {})
    if led_data:
        entities.extend(_led_entities(coordinator))

    # Add LLM request accounting sensors
    llm_data = coordinator.data.get("llm", {})
    if llm_data:
        entities.extend(_llm_entities(coordinator))

    # Add AMD XDNA NPU sensors when the device is present
    npu_data = coordinator.data.get("npu", {})
    if npu_data.get("present"):
        entities.extend(_npu_entities(coordinator))

    # Add fan control sensors when the controller is enabled
    fan_data = coordinator.data.get("fan", {})
    if fan_data.get("enabled"):
        entities.extend(_fan_entities(coordinator))

    async_add_entities(entities)

    # A11: dynamic factories for blocks that may not exist at setup time
    # (for example after upgrading the daemon without reloading the integration).
    def _memory_sensors_factory(coord):
        if (coord.data or {}).get("memory"):
            return _memory_entities(coord)
        return []

    def _gpu_sensors_factory(coord):
        if (coord.data or {}).get("gpu"):
            return _gpu_entities(coord)
        return []

    def _nvme_sensors_factory(coord):
        if (coord.data or {}).get("nvme", {}).get("devices"):
            return _nvme_entities(coord)
        return []

    def _llm_sensors_factory(coord):
        return _llm_entities(coord)

    def _npu_sensors_factory(coord):
        return _npu_entities(coord)

    def _fan_sensors_factory(coord):
        return _fan_entities(coord)

    def _network_sensors_factory(coord):
        return _network_entities(coord)

    def _network_service_sensors_factory(coord):
        return _network_service_entities(coord)

    def _led_sensors_factory(coord):
        return _led_entities(coord)

    if not memory_data:
        coordinator.register_entity_factory(_memory_sensors_factory)
    if not gpu_data:
        coordinator.register_entity_factory(_gpu_sensors_factory)
    if not nvme_data.get("devices"):
        coordinator.register_entity_factory(_nvme_sensors_factory)
    if not npu_data.get("present"):
        coordinator.register_entity_factory(_npu_sensors_factory)
    if not fan_data.get("enabled"):
        coordinator.register_entity_factory(_fan_sensors_factory)
    if not network_data:
        coordinator.register_entity_factory(_network_sensors_factory)
    coordinator.register_entity_factory(_network_service_sensors_factory, persistent=True)
    if not led_data:
        coordinator.register_entity_factory(_led_sensors_factory)
    coordinator.register_entity_factory(_llm_sensors_factory, persistent=True)

    # A11: register a dynamic factory so per-device SMART alert entities appear
    # when they first show up in coordinator data, even if they were absent at
    # setup time.
    _registered_smartd_devices: set[str] = set(
        alert.get("device")
        for alert in smartd_data.get("alerts", [])
        if alert.get("device")
    )

    def _smartd_devices_factory(coord):
        data = coord.data or {}
        alerts = data.get("smartd", {}).get("alerts", [])
        new = []
        for alert in alerts:
            dev = alert.get("device")
            if dev and dev not in _registered_smartd_devices:
                _registered_smartd_devices.add(dev)
                new.append(SmartdDeviceSensor(coord, dev))
        return new

    coordinator.register_entity_factory(_smartd_devices_factory)
    coordinator.attach_dynamic_registrar(async_add_entities)


class PowerModeSensor(FrameworkEntity, SensorEntity):
    _attr_name = "Power Mode"
    _attr_unique_id = "power_mode"
    _attr_icon = "mdi:speedometer"

    @property
    def native_value(self):
        return self.coordinator.data.get("mode")


class TunableModeSensor(FrameworkEntity, SensorEntity):
    """Internal performance/powersave tunable gate (diagnostic)."""

    _attr_name = "Tunable Mode"
    _attr_unique_id = "tunable_mode"
    _attr_icon = "mdi:tune"
    _attr_entity_category = EntityCategory.DIAGNOSTIC

    @property
    def native_value(self):
        data = self.coordinator.data
        if "tunable_mode" in data:
            mode = data.get("tunable_mode")
            return mode if mode in ("performance", "powersave") else None
        legacy = data.get("mode")
        return legacy if legacy in ("performance", "powersave") else None


class GamePIDSensor(FrameworkEntity, SensorEntity):
    _attr_name = "Game PID"
    _attr_unique_id = "game_pid"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:identifier"

    @property
    def native_value(self):
        return self.coordinator.data.get("game_pid")


class UptimeSensor(FrameworkEntity, SensorEntity):
    _attr_name = "Uptime"
    _attr_unique_id = "uptime"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_device_class = SensorDeviceClass.DURATION
    _attr_native_unit_of_measurement = UnitOfTime.SECONDS
    _attr_icon = "mdi:clock-outline"

    @property
    def native_value(self):
        return self.coordinator.data.get("uptime_seconds")


class EnergySensor(FrameworkEntity, SensorEntity):
    _attr_device_class = SensorDeviceClass.ENERGY
    _attr_native_unit_of_measurement = UnitOfEnergy.KILO_WATT_HOUR
    _attr_state_class = SensorStateClass.TOTAL
    _attr_suggested_display_precision = 3

    def __init__(self, coordinator, key, name, suffix):
        super().__init__(coordinator)
        self._key = key
        self._attr_name = name
        self._attr_unique_id = f"energy_{suffix}"

    @property
    def native_value(self):
        val = self.coordinator.data.get("power", {}).get(self._key, 0)
        return round(val, 3)


class LifetimeEnergySensor(FrameworkEntity, SensorEntity):
    """Total energy consumed since the metrics state was first persisted."""

    _attr_name = "Energy (Total)"
    _attr_unique_id = "energy_total"
    _attr_device_class = SensorDeviceClass.ENERGY
    _attr_native_unit_of_measurement = UnitOfEnergy.KILO_WATT_HOUR
    _attr_state_class = SensorStateClass.TOTAL_INCREASING
    _attr_suggested_display_precision = 3
    _attr_icon = "mdi:sigma"

    @property
    def native_value(self):
        val = self.coordinator.data.get("power", {}).get("lifetime_energy_kwh", 0)
        return round(val, 3)


class EstimatedTotalPowerSensor(FrameworkEntity, SensorEntity):
    """Estimated total system power: PkgWatt + peripherals + VRM correction."""

    _attr_name = "Estimated Total Power"
    _attr_unique_id = "power_estimated_total"
    _attr_device_class = SensorDeviceClass.POWER
    _attr_native_unit_of_measurement = UnitOfPower.WATT
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:flash"

    @property
    def native_value(self):
        power_data = self.coordinator.data.get("power", {}).get("current", {})
        val = power_data.get("estimated_total_watts", 0)
        return round(val, 2) if val else 0


class PeripheralPowerSensor(FrameworkEntity, SensorEntity):
    """Estimated peripheral power: USB + NVMe + fan + WiFi + Ethernet."""

    _attr_name = "Peripheral Power"
    _attr_unique_id = "power_peripheral"
    _attr_device_class = SensorDeviceClass.POWER
    _attr_native_unit_of_measurement = UnitOfPower.WATT
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:power-plug"

    @property
    def native_value(self):
        power_data = self.coordinator.data.get("power", {}).get("current", {})
        val = power_data.get("peripheral_watts", 0)
        return round(val, 2) if val else 0


class RAMUsedSensor(FrameworkEntity, SensorEntity):
    """RAM in use (MemTotal - MemAvailable)."""

    _attr_name = "RAM Used"
    _attr_unique_id = "ram_used"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        val = self.coordinator.data.get("memory", {}).get("used_bytes", 0)
        return round(val / (1024**3), 2)


class RAMFreeSensor(FrameworkEntity, SensorEntity):
    """Literal MemFree from /proc/meminfo."""

    _attr_name = "RAM Free"
    _attr_unique_id = "ram_free"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        val = self.coordinator.data.get("memory", {}).get("free_bytes", 0)
        return round(val / (1024**3), 2)


class RAMAvailableSensor(FrameworkEntity, SensorEntity):
    """MemAvailable: the kernel's estimate of memory available for new work."""

    _attr_name = "RAM Available"
    _attr_unique_id = "ram_available"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        val = self.coordinator.data.get("memory", {}).get("available_bytes", 0)
        return round(val / (1024**3), 2)


class RAMUsageSensor(FrameworkEntity, SensorEntity):
    """RAM usage percentage."""

    _attr_name = "RAM Usage"
    _attr_unique_id = "ram_usage"
    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:chart-donut"

    @property
    def native_value(self):
        return round(self.coordinator.data.get("memory", {}).get("used_percent", 0), 1)


# SMART Sensors


class SmartdSensorBase(FrameworkEntity, SensorEntity):
    """Base for SMART entities, grouped on their own device."""

    device_key = "smartd"
    device_name = "SMART"
    device_model = "SMART monitor"


class SmartdAlertsSensor(SmartdSensorBase):
    """SMART alerts count sensor."""

    _attr_name = "Alerts"
    _attr_icon = "mdi:alert"
    _attr_unique_id = "smartd_alerts_count"

    @property
    def native_value(self):
        alerts = self.coordinator.data.get("smartd", {}).get("alerts", [])
        return len(alerts)

    @property
    def extra_state_attributes(self):
        return {"alerts": self.coordinator.data.get("smartd", {}).get("alerts", [])}


class SmartdDeviceSensor(SmartdSensorBase):
    """Per-device SMART alert sensor."""

    _attr_icon = "mdi:harddisk"

    def __init__(self, coordinator, device_name):
        super().__init__(coordinator)
        self._device = device_name
        self._attr_name = device_name.replace("/dev/", "")
        self._attr_unique_id = f"smartd_{device_name.replace('/', '_')}"

    @property
    def native_value(self):
        alerts = self.coordinator.data.get("smartd", {}).get("alerts", [])
        if any(a.get("device") == self._device for a in alerts):
            return 1
        return 0

    @property
    def extra_state_attributes(self):
        alerts = self.coordinator.data.get("smartd", {}).get("alerts", [])
        device_alerts = [a for a in alerts if a.get("device") == self._device]
        return {"alerts": device_alerts}


# GPU Sensors


class GPUSensorBase(FrameworkEntity, SensorEntity):
    """Base for GPU entities, grouped on their own device."""

    device_key = "gpu"
    device_name = "GPU"
    device_model = "AMD GPU"


class GPUTemperatureSensor(GPUSensorBase):
    """GPU temperature sensor."""

    _attr_name = "Temperature"
    _attr_unique_id = "gpu_temperature"
    _attr_device_class = SensorDeviceClass.TEMPERATURE
    _attr_native_unit_of_measurement = "°C"
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:thermometer"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        return gpu_data.get("temperature_celsius")


class GPUPowerSensor(GPUSensorBase):
    """GPU power sensor."""

    _attr_name = "Power"
    _attr_unique_id = "gpu_power"
    _attr_device_class = SensorDeviceClass.POWER
    _attr_native_unit_of_measurement = UnitOfPower.WATT
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:flash"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        return gpu_data.get("power_watts")


class GPUVRAMUsedSensor(GPUSensorBase):
    """GPU VRAM used sensor."""

    _attr_name = "VRAM Used"
    _attr_unique_id = "gpu_vram_used"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        vram_bytes = gpu_data.get("vram_used_bytes", 0)
        return round(vram_bytes / (1024**3), 2)


class GPUVRAMTotalSensor(GPUSensorBase):
    """GPU VRAM total sensor."""

    _attr_name = "VRAM Total"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_unique_id = "gpu_vram_total"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        vram_bytes = gpu_data.get("vram_total_bytes", 0)
        return round(vram_bytes / (1024**3), 2)


class GPUVRAMFreeSensor(GPUSensorBase):
    """GPU VRAM free sensor."""

    _attr_name = "VRAM Free"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_unique_id = "gpu_vram_free"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        free = gpu_data.get("vram_free_bytes")
        if free is None:
            free = max(
                gpu_data.get("vram_total_bytes", 0)
                - gpu_data.get("vram_used_bytes", 0),
                0,
            )
        return round(free / (1024**3), 2)


class GPUVRAMUsageSensor(GPUSensorBase):
    """GPU VRAM usage percentage."""

    _attr_name = "VRAM Usage"
    _attr_unique_id = "gpu_vram_usage"
    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:chart-donut"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        percent = gpu_data.get("vram_used_percent")
        if percent is None:
            total = gpu_data.get("vram_total_bytes", 0)
            used = gpu_data.get("vram_used_bytes", 0)
            percent = (used / total * 100) if total else 0
        return round(percent, 1)


class GPUTTGUsedSensor(GPUSensorBase):
    """GPU GTT used sensor."""

    _attr_name = "GTT Used"
    _attr_unique_id = "gpu_gtt_used"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        gtt_bytes = gpu_data.get("gtt_used_bytes", 0)
        return round(gtt_bytes / (1024**3), 2)


class GPUTTGTotalSensor(GPUSensorBase):
    """GPU GTT total sensor."""

    _attr_name = "GTT Total"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_unique_id = "gpu_gtt_total"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        gtt_bytes = gpu_data.get("gtt_total_bytes", 0)
        return round(gtt_bytes / (1024**3), 2)


class GPUTTGFreeSensor(GPUSensorBase):
    """GPU GTT free sensor."""

    _attr_name = "GTT Free"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_unique_id = "gpu_gtt_free"
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_suggested_display_precision = 2
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        free = gpu_data.get("gtt_free_bytes")
        if free is None:
            free = max(
                gpu_data.get("gtt_total_bytes", 0) - gpu_data.get("gtt_used_bytes", 0),
                0,
            )
        return round(free / (1024**3), 2)


class GPUTTGUsageSensor(GPUSensorBase):
    """GPU GTT usage percentage."""

    _attr_name = "GTT Usage"
    _attr_unique_id = "gpu_gtt_usage"
    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:chart-donut"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        percent = gpu_data.get("gtt_used_percent")
        if percent is None:
            total = gpu_data.get("gtt_total_bytes", 0)
            used = gpu_data.get("gtt_used_bytes", 0)
            percent = (used / total * 100) if total else 0
        return round(percent, 1)


class GPUCPUUsageSensor(FrameworkEntity, SensorEntity):
    """System CPU usage sensor."""

    _attr_name = "CPU Usage"
    _attr_unique_id = "cpu_usage"
    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:cpu-64-bit"

    @property
    def native_value(self):
        gpu_data = self.coordinator.data.get("gpu", {})
        return round(gpu_data.get("cpu_usage_percent", 0), 1)


class GPUFCLKFrequencySensor(GPUSensorBase):
    """Active GPU Data Fabric clock and FCLK control diagnostics."""

    _attr_name = "FCLK Frequency"
    _attr_unique_id = "gpu_fclk_frequency"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_native_unit_of_measurement = UnitOfFrequency.MEGAHERTZ
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_icon = "mdi:memory"

    @property
    def _fclk(self):
        return (self.coordinator.data.get("gpu") or {}).get("fclk") or {}

    @property
    def available(self):
        return (
            self.coordinator.last_update_success
            and "gpu" in (self.coordinator.data or {})
            and bool(self._fclk.get("supported"))
        )

    @property
    def native_value(self):
        if not self._fclk.get("supported"):
            return None
        return self._fclk.get("active_frequency_mhz")

    @property
    def extra_state_attributes(self):
        fclk = self._fclk
        return {
            "supported": bool(fclk.get("supported")),
            "configured_mode": fclk.get("configured_mode"),
            "configured_index": fclk.get("configured_index"),
            "performance_level": fclk.get("performance_level"),
            "active_index": fclk.get("active_index"),
            "active_frequency_mhz": fclk.get("active_frequency_mhz"),
            "states": fclk.get("states") or [],
            "pending": bool(fclk.get("pending")),
            "retrying": bool(fclk.get("retrying")),
            "last_error": fclk.get("last_error") or "",
        }


class CPUTemperatureSensor(FrameworkEntity, SensorEntity):
    """CPU die temperature from k10temp."""

    _attr_name = "CPU Temperature"
    _attr_unique_id = "cpu_temperature"
    _attr_device_class = SensorDeviceClass.TEMPERATURE
    _attr_native_unit_of_measurement = "°C"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:thermometer"

    @property
    def native_value(self):
        value = (self.coordinator.data.get("gpu") or {}).get("cpu_temperature_celsius")
        return value if value else None


# NVMe Sensors


class NVMeDeviceSensor(FrameworkEntity, SensorEntity):
    """Base class for per-NVMe-device sensors."""

    sensor_key = ""
    sensor_name = ""
    value_key = ""
    native_unit = None
    device_class = None
    state_class = SensorStateClass.MEASUREMENT
    scale = 1
    precision = None
    icon_name = "mdi:harddisk"

    def __init__(self, coordinator, device):
        # Set the device before the base initializer: device_info reads it.
        self._device = device
        super().__init__(coordinator)
        self._attr_name = self.sensor_name
        self._attr_unique_id = f"nvme_{device.replace('/', '_')}_{self.sensor_key}"
        self._attr_native_unit_of_measurement = self.native_unit
        self._attr_device_class = self.device_class
        self._attr_state_class = self.state_class
        self._attr_icon = self.icon_name
        if self.precision is not None:
            self._attr_suggested_display_precision = self.precision

    @property
    def device_key(self):
        return f"nvme:{self._device}"

    @property
    def device_name(self):
        return f"NVMe {self._device.replace('/dev/', '')}"

    @property
    def device_model(self):
        return self._device_data.get("model") or "NVMe SSD"

    @property
    def device_info(self):
        info = super().device_info
        # The base sets the daemon version; a drive's software version is its
        # firmware, so never fall back to the daemon version here.
        info.pop("sw_version", None)
        firmware = self._device_data.get("firmware")
        if firmware:
            info["sw_version"] = firmware
        return info

    @property
    def _device_data(self):
        nvme = self.coordinator.data.get("nvme", {})
        for device in nvme.get("devices", []):
            if device.get("device") == self._device:
                return device
        return {}

    @property
    def native_value(self):
        value = self._device_data.get(self.value_key)
        if value is None:
            return None
        if isinstance(value, (int, float)) and self.scale != 1:
            value = value / self.scale
            return round(value, self.precision or 2)
        return value


class NVMeHealthSensor(NVMeDeviceSensor):
    sensor_key = "health"
    sensor_name = "Health"
    value_key = "health"
    state_class = None

    @property
    def icon(self):
        return {
            "ok": "mdi:check-circle",
            "warning": "mdi:alert",
            "critical": "mdi:alert-octagon",
        }.get(self.native_value, "mdi:harddisk")


class NVMePercentageUsedSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "percentage_used"
    sensor_name = "Percentage Used"
    value_key = "percentage_used"
    native_unit = "%"
    precision = 0
    icon_name = "mdi:chart-donut"


class NVMeAvailableSpareSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "available_spare"
    sensor_name = "Available Spare"
    value_key = "available_spare"
    native_unit = "%"
    precision = 0
    icon_name = "mdi:shield-check"


class NVMeMediaErrorsSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "media_errors"
    sensor_name = "Media Errors"
    value_key = "media_errors"
    icon_name = "mdi:alert-circle"

    @property
    def icon(self):
        return (
            "mdi:alert-circle"
            if (self.native_value or 0) > 0
            else "mdi:check-circle-outline"
        )


class NVMeErrorLogSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "error_log_entries"
    sensor_name = "Error Log Entries"
    value_key = "error_log_entries"
    icon_name = "mdi:file-document-outline"

    @property
    def icon(self):
        return (
            "mdi:file-alert"
            if (self.native_value or 0) > 0
            else "mdi:file-document-outline"
        )


class NVMeCriticalWarningSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "critical_warning"
    sensor_name = "Critical Warning"
    value_key = "critical_warning"
    icon_name = "mdi:alert-octagon"

    @property
    def icon(self):
        return (
            "mdi:alert-octagon"
            if (self.native_value or 0) > 0
            else "mdi:check-circle-outline"
        )


class NVMeTemperatureSensor(NVMeDeviceSensor):
    sensor_key = "temperature"
    sensor_name = "Temperature"
    value_key = "temperature_celsius"
    native_unit = "°C"
    device_class = SensorDeviceClass.TEMPERATURE
    precision = 0
    icon_name = "mdi:thermometer"


class NVMeDataWrittenSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "data_written"
    sensor_name = "Data Written"
    value_key = "data_written_bytes"
    native_unit = UnitOfInformation.TERABYTES
    device_class = SensorDeviceClass.DATA_SIZE
    scale = 1000**4
    precision = 2
    icon_name = "mdi:database"


class NVMePowerOnHoursSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "power_on_hours"
    sensor_name = "Power-On Hours"
    value_key = "power_on_hours"
    native_unit = UnitOfTime.HOURS
    device_class = SensorDeviceClass.DURATION
    state_class = SensorStateClass.TOTAL_INCREASING
    icon_name = "mdi:clock-outline"


class NVMeUnsafeShutdownsSensor(NVMeDeviceSensor):
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    sensor_key = "unsafe_shutdowns"
    sensor_name = "Unsafe Shutdowns"
    value_key = "unsafe_shutdowns"
    state_class = SensorStateClass.TOTAL_INCREASING
    icon_name = "mdi:power-plug-off"


NVME_SENSOR_CLASSES = [
    NVMeHealthSensor,
    NVMePercentageUsedSensor,
    NVMeAvailableSpareSensor,
    NVMeMediaErrorsSensor,
    NVMeErrorLogSensor,
    NVMeCriticalWarningSensor,
    NVMeTemperatureSensor,
    NVMeDataWrittenSensor,
    NVMePowerOnHoursSensor,
    NVMeUnsafeShutdownsSensor,
]


class StorageSensorBase(FrameworkEntity, SensorEntity):
    """Base for aggregate storage entities."""

    device_key = "storage"
    device_name = "Storage"
    device_model = "NVMe monitor"


class NVMeStatusSensor(StorageSensorBase):
    """Aggregated NVMe polling status and diagnostics."""

    _attr_name = "Status"
    _attr_unique_id = "nvme_status"
    _attr_icon = "mdi:harddisk"
    _attr_entity_category = EntityCategory.DIAGNOSTIC

    @property
    def _nvme(self):
        return self.coordinator.data.get("nvme") or {}

    @property
    def native_value(self):
        nvme = self._nvme
        if not nvme or not nvme.get("enabled", True):
            return "disabled"
        if nvme.get("last_error"):
            return "error"
        devices = nvme.get("devices") or []
        if not devices:
            return "no_devices"
        health = [device.get("health", "ok") for device in devices]
        if "critical" in health:
            return "critical"
        if "warning" in health:
            return "warning"
        return "ok"

    @property
    def extra_state_attributes(self):
        nvme = self._nvme
        devices = nvme.get("devices") or []
        return {
            "enabled": nvme.get("enabled"),
            "last_error": nvme.get("last_error"),
            "last_update": nvme.get("last_update"),
            "device_count": len(devices),
            "devices": [
                {
                    "device": device.get("device"),
                    "health": device.get("health"),
                    "issues": device.get("issues") or [],
                }
                for device in devices
            ],
        }


class ConfigurationSensor(FrameworkEntity, SensorEntity):
    """Sanitized file-backed daemon configuration mirrored from /status."""

    _attr_name = "Configuration"
    _attr_unique_id = "configuration"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:cog-outline"

    @property
    def available(self):
        return self.coordinator.last_update_success and "config" in (self.coordinator.data or {})

    @property
    def native_value(self):
        return "synced" if self.coordinator.data.get("config") else None

    @property
    def extra_state_attributes(self):
        attrs = dict(self.coordinator.data.get("config") or {})
        attrs["restart_required"] = bool(
            self.coordinator.data.get("restart_required", False)
        )
        return attrs


class DaemonHealthSensor(FrameworkEntity, SensorEntity):
    """Overall daemon health from /status.health."""

    _attr_name = "Daemon Health"
    _attr_unique_id = "daemon_health"
    _attr_icon = "mdi:heart-pulse"
    _attr_entity_category = EntityCategory.DIAGNOSTIC

    @property
    def _health(self):
        return self.coordinator.data.get("health") or {}

    @property
    def native_value(self):
        return self._health.get("status", "unknown")

    @property
    def extra_state_attributes(self):
        health = self._health
        monitors = health.get("monitors") or {}
        return {
            "version": health.get("version"),
            "turbostat": monitors.get("turbostat"),
            "smartd": monitors.get("smartd"),
            "nvme": monitors.get("nvme"),
            "llm": monitors.get("llm"),
            "npu": monitors.get("npu"),
            "gpu": monitors.get("gpu"),
            "network": monitors.get("network"),
            "llm_last_error": (self.coordinator.data.get("llm") or {}).get(
                "last_error"
            ),
            "power_sample_age_seconds": health.get("power_sample_age_seconds"),
            "memory_used_percent": health.get("memory_used_percent"),
            "metrics_state": health.get("metrics_state"),
        }


# AMD XDNA NPU Sensors


class NpuSensorBase(FrameworkEntity, SensorEntity):
    """Base class for AMD XDNA NPU sensors."""

    device_key = "npu"
    device_name = "NPU"
    device_model = "AMD XDNA NPU"

    @property
    def _npu(self):
        return self.coordinator.data.get("npu") or {}

    @property
    def available(self):
        return bool(self._npu.get("present"))


class NpuPowerSensor(NpuSensorBase):
    """NPU power draw reported by the platform telemetry."""

    _attr_name = "Power"
    _attr_unique_id = "npu_power"
    _attr_device_class = SensorDeviceClass.POWER
    _attr_native_unit_of_measurement = UnitOfPower.WATT
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 3
    _attr_icon = "mdi:expansion-card"

    @property
    def native_value(self):
        return round(self._npu.get("power_watts", 0), 3)


class NpuColumnUtilizationSensor(NpuSensorBase):
    """Mean AIE column utilization, with the per-column values as attributes."""

    _attr_name = "Column Utilization"
    _attr_unique_id = "npu_column_utilization"
    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:chart-bar"

    @property
    def native_value(self):
        return round(self._npu.get("column_utilization_avg", 0), 1)

    @property
    def extra_state_attributes(self):
        return {
            "max": self._npu.get("column_utilization_max", 0),
            "columns": self._npu.get("column_utilization", []),
        }


class NpuMPNPUClockSensor(NpuSensorBase):
    """Current MP-NPU clock."""

    _attr_name = "MP-NPU Clock"
    _attr_unique_id = "npu_mp_npu_clock"
    _attr_device_class = SensorDeviceClass.FREQUENCY
    _attr_native_unit_of_measurement = UnitOfFrequency.MEGAHERTZ
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:sine-wave"

    @property
    def native_value(self):
        return self._npu.get("mp_npu_clock_mhz", 0)


class NpuHClockSensor(NpuSensorBase):
    """Current H clock."""

    _attr_name = "H Clock"
    _attr_unique_id = "npu_h_clock"
    _attr_device_class = SensorDeviceClass.FREQUENCY
    _attr_native_unit_of_measurement = UnitOfFrequency.MEGAHERTZ
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:sine-wave"

    @property
    def native_value(self):
        return self._npu.get("h_clock_mhz", 0)

    @property
    def extra_state_attributes(self):
        return {"max_mhz": self._npu.get("npu_clk_max_mhz", 0)}


class NpuTOPsSensor(NpuSensorBase):
    """Current TOPs, with the device maximum as an attribute."""

    _attr_name = "TOPs"
    _attr_unique_id = "npu_tops"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 0
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:speedometer"

    @property
    def native_value(self):
        return self._npu.get("tops_current", 0)

    @property
    def extra_state_attributes(self):
        return {"max": self._npu.get("tops_max", 0)}


class NpuActiveContextsSensor(NpuSensorBase):
    """Number of hardware contexts currently allocated on the NPU."""

    _attr_name = "Active Contexts"
    _attr_unique_id = "npu_active_contexts"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:account-multiple"

    @property
    def native_value(self):
        return len(self._npu.get("contexts") or [])

    @property
    def extra_state_attributes(self):
        return {
            "max": self._npu.get("tasks_max", 0),
            "contexts": self._npu.get("contexts") or [],
        }


class NpuFirmwareSensor(NpuSensorBase):
    """NPU firmware version."""

    _attr_name = "Firmware"
    _attr_unique_id = "npu_firmware"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:chip"

    @property
    def native_value(self):
        return self._npu.get("firmware_version") or "unknown"


class NpuPowerStateSensor(NpuSensorBase):
    """NPU PCI power state (D0 while active, D3hot while suspended)."""

    _attr_name = "Power State"
    _attr_unique_id = "npu_power_state"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:power-plug"

    @property
    def native_value(self):
        return self._npu.get("power_state") or "unknown"


def build_npu_entities(coord):
    """Return the NPU sensors for a coordinator snapshot.

    An absent or disabled NPU yields no entities; the presence binary sensor and
    the power-mode select live in their own platforms.
    """
    npu = (coord.data or {}).get("npu") or {}
    if not npu.get("present"):
        return []
    return [
        NpuPowerSensor(coord),
        NpuColumnUtilizationSensor(coord),
        NpuMPNPUClockSensor(coord),
        NpuHClockSensor(coord),
        NpuTOPsSensor(coord),
        NpuActiveContextsSensor(coord),
        NpuFirmwareSensor(coord),
        NpuPowerStateSensor(coord),
    ]


# Fan Control Sensors


class FanSensorBase(FrameworkEntity, SensorEntity):
    """Base class for EC fan sensors."""

    device_key = "fan"
    device_name = "Fan"
    device_model = "EC fan"

    @property
    def _fan(self):
        return self.coordinator.data.get("fan") or {}

    @property
    def _sensors(self):
        return self._fan.get("sensors") or {}

    @property
    def available(self):
        return (
            self.coordinator.last_update_success
            and bool(self._fan.get("enabled"))
            and bool(self._fan.get("supported", True))
        )


class FanSpeedSensor(FanSensorBase):
    """Measured fan speed."""

    _attr_name = "Speed"
    _attr_unique_id = "fan_speed"
    _attr_native_unit_of_measurement = "RPM"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:fan"

    @property
    def native_value(self):
        return self._sensors.get("fan_rpm")


class FanDutySensor(FanSensorBase):
    """Duty currently commanded by the daemon."""

    _attr_name = "Duty"
    _attr_unique_id = "fan_duty"
    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:fan-auto"

    @property
    def native_value(self):
        return self._fan.get("duty_percent")


class FanBoardTemperatureSensor(FanSensorBase):
    """Hottest mainboard sensor reported by the EC."""

    _attr_name = "Mainboard Temperature"
    _attr_unique_id = "fan_board_temperature"
    _attr_device_class = SensorDeviceClass.TEMPERATURE
    _attr_native_unit_of_measurement = "°C"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:thermometer"

    @property
    def native_value(self):
        return self._sensors.get("board_celsius")


class FanCPUTemperatureSensor(FanSensorBase):
    """CPU temperature reported by the EC."""

    _attr_name = "CPU Board Temperature"
    _attr_unique_id = "fan_cpu_temperature"
    _attr_device_class = SensorDeviceClass.TEMPERATURE
    _attr_native_unit_of_measurement = "°C"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:thermometer"

    @property
    def native_value(self):
        return self._sensors.get("cpu_ec_celsius")


def build_fan_entities(coord):
    """Return the fan sensors for a coordinator snapshot."""
    fan = (coord.data or {}).get("fan") or {}
    if not fan.get("enabled"):
        return []
    return [
        FanSpeedSensor(coord),
        FanDutySensor(coord),
        FanBoardTemperatureSensor(coord),
        FanCPUTemperatureSensor(coord),
    ]


# Network Audit Sensors

NETWORK_INVENTORY_LIMIT = 100
NETWORK_SERVICE_LIMIT = 50


def _network_service_key(socket):
    """Stable grouping key: container, then systemd unit, then process."""
    container = socket.get("container_id") or socket.get("container")
    if container:
        return f"container:{str(container)[:12]}"
    if socket.get("unit"):
        return f"unit:{socket['unit']}"
    if socket.get("process"):
        return f"process:{socket['process']}"
    if socket.get("pid"):
        return f"pid:{socket['pid']}"
    return "unknown"


def _network_service_name(socket):
    container = socket.get("container")
    if container:
        return container
    if socket.get("container_id"):
        return str(socket["container_id"])[:12]
    return socket.get("unit") or socket.get("process") or "unknown"


def group_network_services(listening):
    """Group listening sockets into stable service buckets."""
    groups = {}
    order = []
    for socket in listening:
        key = _network_service_key(socket)
        if key not in groups:
            groups[key] = {"key": key, "name": _network_service_name(socket), "sockets": []}
            order.append(key)
        groups[key]["sockets"].append(socket)
    return [groups[key] for key in order]


def _service_unique_id(key):
    slug = re.sub(r"[^a-z0-9]+", "_", key.lower()).strip("_")[:40] or "unknown"
    digest = hashlib.sha256(key.encode()).hexdigest()[:8]
    return f"network_service_{slug}_{digest}"


class NetworkSensorBase(FrameworkEntity, SensorEntity):
    """Base for the automatically discovered local network inventory."""

    device_key = "network"
    device_name = "Network"
    device_model = "Network audit"
    _attr_entity_category = EntityCategory.DIAGNOSTIC

    @property
    def available(self):
        return self.coordinator.last_update_success and "network" in (self.coordinator.data or {})

    @property
    def _network(self):
        return (self.coordinator.data or {}).get("network") or {}

    @property
    def _listening(self):
        return self._network.get("listening") or []


class NetworkListeningTCPSensor(NetworkSensorBase):
    """Count listening TCP sockets, including IPv6."""

    _attr_name = "Listening TCP"
    _attr_unique_id = "network_listening_tcp"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_icon = "mdi:lan-connect"

    @property
    def native_value(self):
        return sum(
            1 for s in self._listening if s.get("protocol", "").startswith("tcp")
        )


class NetworkListeningUDPSensor(NetworkSensorBase):
    """Count bound, unconnected UDP sockets, including IPv6."""

    _attr_name = "Listening UDP"
    _attr_unique_id = "network_listening_udp"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_icon = "mdi:lan-connect"

    @property
    def native_value(self):
        return sum(
            1 for s in self._listening if s.get("protocol", "").startswith("udp")
        )


class NetworkInventorySensor(NetworkSensorBase):
    """Full port-to-process/service/container inventory as attributes."""

    _attr_name = "Listening Inventory"
    _attr_unique_id = "network_listening_inventory"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_icon = "mdi:lan"

    @property
    def native_value(self):
        return len(self._listening)

    @property
    def extra_state_attributes(self):
        listening = self._listening
        sockets = []
        for item in listening[:NETWORK_INVENTORY_LIMIT]:
            sockets.append(
                {
                    key: item[key]
                    for key in (
                        "protocol",
                        "address",
                        "port",
                        "pid",
                        "process",
                        "unit",
                        "container",
                        "container_id",
                        "runtime",
                    )
                    if item.get(key) not in (None, "", 0)
                }
            )
        return {
            "sockets": sockets,
            "truncated": len(listening) > NETWORK_INVENTORY_LIMIT,
            "last_update": self._network.get("last_update"),
            "last_error": self._network.get("last_error"),
        }


class NetworkServiceSensor(NetworkSensorBase):
    """Ports and owner details for one service, unit or container."""

    _attr_entity_category = None
    _attr_icon = "mdi:server-network"

    def __init__(self, coordinator, key):
        super().__init__(coordinator)
        self._key = key
        sockets = self._sockets
        name = sockets[0] if sockets else None
        display = _network_service_name(name) if name else "unknown"
        self._attr_name = f"Service {display}"
        self._attr_unique_id = _service_unique_id(key)

    @property
    def _sockets(self):
        return [s for s in self._listening if _network_service_key(s) == self._key]

    @property
    def available(self):
        return super().available and bool(self._sockets)

    @property
    def native_value(self):
        sockets = self._sockets
        if not sockets:
            return None
        distinct = {
            (socket.get("port"), str(socket.get("protocol", "")).removesuffix("6"))
            for socket in sockets
        }
        if len(distinct) == 1:
            port, protocol = next(iter(distinct))
            return f"{port}/{protocol}"
        return f"{len(distinct)} ports"

    @property
    def extra_state_attributes(self):
        sockets = self._sockets[:NETWORK_INVENTORY_LIMIT]
        ports = []
        for socket in sockets:
            ports.append({
                "protocol": socket.get("protocol"),
                "address": socket.get("address"),
                "port": socket.get("port"),
            })
        ports = sorted(ports, key=lambda item: (item["port"] or 0, item["protocol"] or ""))
        first = sockets[0] if sockets else {}
        return {
            "service": _network_service_name(first) if first else None,
            "ports": ports,
            "addresses": sorted({s.get("address") for s in sockets if s.get("address")}),
            "pids": sorted({s.get("pid") for s in sockets if s.get("pid")}),
            "processes": sorted({s.get("process") for s in sockets if s.get("process")}),
            "unit": first.get("unit"),
            "container": first.get("container"),
            "container_id": first.get("container_id"),
            "runtime": first.get("runtime"),
            "socket_count": len(self._sockets),
            "truncated": len(self._sockets) > NETWORK_INVENTORY_LIMIT,
            "last_error": self._network.get("last_error"),
        }


class NetworkFirewallRulesSensor(NetworkSensorBase):
    """Number of rules in the detected local firewall backend."""

    _attr_name = "Firewall Rules"
    _attr_unique_id = "network_firewall_rules"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_icon = "mdi:shield-lock"

    @property
    def native_value(self):
        return (self._network.get("firewall") or {}).get("rules", 0)

    @property
    def extra_state_attributes(self):
        firewall = self._network.get("firewall") or {}
        allowed = firewall.get("allowed") or []
        return {
            "allowed": allowed[:NETWORK_INVENTORY_LIMIT],
            "truncated": len(allowed) > NETWORK_INVENTORY_LIMIT,
            "error": firewall.get("error"),
        }


class NetworkFirewallBackendSensor(NetworkSensorBase):
    """Detected firewall backend: nftables, iptables, firewalld or unsupported."""

    _attr_name = "Firewall Backend"
    _attr_unique_id = "network_firewall_backend"
    _attr_icon = "mdi:shield-outline"

    @property
    def native_value(self):
        return (self._network.get("firewall") or {}).get("backend")


def build_network_entities(coord):
    """Return aggregate network sensors when the daemon supplies the block."""
    if not (coord.data or {}).get("network"):
        return []
    return [
        NetworkListeningTCPSensor(coord),
        NetworkListeningUDPSensor(coord),
        NetworkInventorySensor(coord),
        NetworkFirewallRulesSensor(coord),
        NetworkFirewallBackendSensor(coord),
    ]


def build_network_service_entities(coord, registered):
    """Return newly discovered service entities, up to the safety limit."""
    network = (coord.data or {}).get("network") or {}
    groups = group_network_services(network.get("listening") or [])
    entities = []
    for group in groups:
        if group["key"] in registered:
            continue
        if len(registered) >= NETWORK_SERVICE_LIMIT:
            break
        registered.add(group["key"])
        entities.append(NetworkServiceSensor(coord, group["key"]))
    return entities


# RGB Keyboard LED Sensors


class LedStatusSensor(FrameworkEntity, SensorEntity):
    """Current RGB keyboard effect and controller health."""

    device_key = "led"
    device_name = "LED"
    device_model = "RGB keyboard"
    _attr_name = "Status"
    _attr_unique_id = "led_status"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:led-strip"

    @property
    def _led(self):
        return (self.coordinator.data or {}).get("led") or {}

    @property
    def available(self):
        return self.coordinator.last_update_success and "led" in (self.coordinator.data or {})

    @property
    def native_value(self):
        return self._led.get("mode")

    @property
    def extra_state_attributes(self):
        return {
            "supported": self._led.get("supported"),
            "frame": self._led.get("frame"),
            "frame_interval_ms": self._led.get("frame_interval_ms"),
            "last_update": self._led.get("last_update"),
            "last_error": self._led.get("last_error"),
        }


def build_led_entities(coord):
    """Return the RGB keyboard status entity when the daemon supplies it."""
    if not (coord.data or {}).get("led"):
        return []
    return [LedStatusSensor(coord)]


# LLM Request Accounting Sensors


class LLMSensorBase(FrameworkEntity, SensorEntity):
    """Base class for LLM request accounting sensors."""

    device_key = "llm"
    device_name = "LLM"
    device_model = "LLM accounting"

    @property
    def _llm(self):
        return self.coordinator.data.get("llm") or {}

    @property
    def _today(self):
        return self._llm.get("today") or {}

    @property
    def _history(self):
        return self._llm.get("days") or []


class LLMRequestsTotalSensor(LLMSensorBase):
    """Total number of counted LLM requests since accounting state was created."""

    _attr_name = "Requests (Total)"
    _attr_unique_id = "llm_requests_total"
    _attr_state_class = SensorStateClass.TOTAL_INCREASING
    _attr_icon = "mdi:message-processing"

    @property
    def native_value(self):
        return self._llm.get("total", {}).get("count", 0)

    @property
    def extra_state_attributes(self):
        total = self._llm.get("total", {})
        return {
            "total_duration_secs": total.get("total_duration_secs", 0),
            "total_energy_kwh": total.get("total_energy_kwh", 0),
            "total_cost": total.get("total_cost", 0),
            "currency": self._llm.get("currency", ""),
            "last_request": self._llm.get("last_request"),
            "history": self._history,
        }


class LLMRequestsTodaySensor(LLMSensorBase):
    """Number of counted LLM requests today (UTC)."""

    _attr_name = "Requests Today"
    _attr_unique_id = "llm_requests_today"
    _attr_state_class = SensorStateClass.TOTAL_INCREASING
    _attr_icon = "mdi:calendar-today"

    @property
    def native_value(self):
        return self._today.get("total", 0)

    @property
    def extra_state_attributes(self):
        return {
            "date": self._today.get("date"),
            "by_ip": self._today.get("by_ip", {}),
            "by_group": self._today.get("by_group", {}),
            "history": self._history,
        }


class LLMEnergyTodaySensor(LLMSensorBase):
    """Energy attributed to today's LLM requests."""

    _attr_name = "Energy Today"
    _attr_unique_id = "llm_energy_today"
    _attr_device_class = SensorDeviceClass.ENERGY
    _attr_native_unit_of_measurement = UnitOfEnergy.KILO_WATT_HOUR
    _attr_state_class = SensorStateClass.TOTAL
    _attr_suggested_display_precision = 4
    _attr_icon = "mdi:lightning-bolt"

    @property
    def native_value(self):
        return round(self._today.get("total_energy_kwh", 0), 4)


class LLMCostTodaySensor(LLMSensorBase):
    """Cost attributed to today's LLM requests."""

    _attr_name = "Cost Today"
    _attr_unique_id = "llm_cost_today"
    _attr_device_class = SensorDeviceClass.MONETARY
    _attr_state_class = SensorStateClass.TOTAL
    _attr_suggested_display_precision = 4
    _attr_icon = "mdi:cash"

    @property
    def native_value(self):
        return round(self._today.get("total_cost", 0), 4)

    @property
    def native_unit_of_measurement(self):
        return self._llm.get("currency") or None

    @property
    def extra_state_attributes(self):
        return {
            "currency": self._llm.get("currency", ""),
            "price_per_kwh": self._llm.get("price_per_kwh", 0),
            "total_cost": self._llm.get("total", {}).get("total_cost", 0),
        }


class LLMGroupRequestsSensor(LLMSensorBase):
    """Requests today for one IP group."""

    _attr_state_class = SensorStateClass.TOTAL_INCREASING
    _attr_icon = "mdi:account-group"

    def __init__(self, coordinator, group):
        super().__init__(coordinator)
        self._group = group
        self._attr_name = f"{group.title()} Requests Today"
        self._attr_unique_id = f"llm_group_{group}_requests"

    @property
    def native_value(self):
        return self._today.get("by_group", {}).get(self._group, 0)

    @property
    def extra_state_attributes(self):
        return {"group": self._group, "date": self._today.get("date")}


class LLMGroupPercentSensor(LLMSensorBase):
    """Share of today's requests attributed to one IP group."""

    _attr_native_unit_of_measurement = "%"
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 1
    _attr_icon = "mdi:chart-donut"

    def __init__(self, coordinator, group):
        super().__init__(coordinator)
        self._group = group
        self._attr_name = f"{group.title()} Requests Today Share"
        self._attr_unique_id = f"llm_group_{group}_percent"

    @property
    def native_value(self):
        total = self._today.get("total", 0)
        if not total:
            return 0
        count = self._today.get("by_group", {}).get(self._group, 0)
        return round(count / total * 100, 1)

    @property
    def extra_state_attributes(self):
        return {
            "group": self._group,
            "date": self._today.get("date"),
            "requests": self._today.get("by_group", {}).get(self._group, 0),
            "total_requests": self._today.get("total", 0),
        }


class LLMIPRequestsSensor(LLMSensorBase):
    """Requests today from one client IP."""

    _attr_state_class = SensorStateClass.TOTAL_INCREASING
    _attr_icon = "mdi:ip-network"

    def __init__(self, coordinator, ip):
        super().__init__(coordinator)
        self._ip = ip
        self._attr_name = f"{ip} Requests Today"
        self._attr_unique_id = f"llm_ip_{ip.replace('.', '_').replace(':', '_')}"

    @property
    def native_value(self):
        return self._today.get("by_ip", {}).get(self._ip, 0)

    @property
    def extra_state_attributes(self):
        total = self._today.get("total", 0)
        count = self._today.get("by_ip", {}).get(self._ip, 0)
        percent = round(count / total * 100, 1) if total else 0
        return {
            "ip": self._ip,
            "date": self._today.get("date"),
            "requests": count,
            "percent": percent,
        }


# Upper bound on per-IP sensors. Client addresses are unbounded in principle
# (DHCP churn, IPv6 privacy addresses), so the integration caps how many
# entity rows it creates. The full per-IP data stays in the attributes.
MAX_LLM_IP_SENSORS = 25


def build_llm_entities(coord, registered):
    """Return the LLM sensors that have not been created yet.

    registered holds the (kind, name) pairs already added and is updated in
    place, so this can be used as a persistent entity factory: a group or a
    client that shows up later gets its entities without a reload.
    """
    llm = (coord.data or {}).get("llm")
    if not llm:
        return []

    new = []
    if ("base", "") not in registered:
        registered.add(("base", ""))
        new.extend(
            [
                LLMRequestsTotalSensor(coord),
                LLMRequestsTodaySensor(coord),
                LLMEnergyTodaySensor(coord),
                LLMCostTodaySensor(coord),
            ]
        )

    for group in llm.get("by_group") or {}:
        key = ("group", group)
        if key in registered:
            continue
        registered.add(key)
        new.append(LLMGroupRequestsSensor(coord, group))
        new.append(LLMGroupPercentSensor(coord, group))

    ip_count = sum(1 for kind, _ in registered if kind == "ip")
    for ip in llm.get("by_ip") or {}:
        if ip_count >= MAX_LLM_IP_SENSORS:
            break
        key = ("ip", ip)
        if key in registered:
            continue
        registered.add(key)
        ip_count += 1
        new.append(LLMIPRequestsSensor(coord, ip))

    return new


# System Info Sensors


class KernelVersionSensor(FrameworkEntity, SensorEntity):
    """Kernel version sensor."""

    _attr_name = "Kernel Version"
    _attr_unique_id = "kernel_version"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:linux"

    @property
    def native_value(self):
        return self.coordinator.data.get("system_info", {}).get(
            "kernel_version", "Unknown"
        )


class OSSensor(FrameworkEntity, SensorEntity):
    """Operating system sensor — shows 'Name Version' (e.g. 'Gentoo 2.18')."""

    _attr_name = "Operating System"
    _attr_unique_id = "operating_system"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:desktop-classic"

    @property
    def native_value(self):
        sysinfo = self.coordinator.data.get("system_info", {})
        name = sysinfo.get("os_name", "")
        version = sysinfo.get("os_version", "")
        if name and version:
            return f"{name} {version}"
        return name or "Unknown"


class CPUModelSensor(FrameworkEntity, SensorEntity):
    """CPU model name sensor."""

    _attr_name = "CPU Model"
    _attr_unique_id = "cpu_model"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:cpu-64-bit"

    @property
    def native_value(self):
        return self.coordinator.data.get("system_info", {}).get("cpu_model", "Unknown")

    @property
    def extra_state_attributes(self):
        sysinfo = self.coordinator.data.get("system_info", {})
        return {"cpu_count": sysinfo.get("cpu_count", 0)}


class TotalRAMSensor(FrameworkEntity, SensorEntity):
    """Total system RAM sensor."""

    _attr_name = "Total RAM"
    _attr_unique_id = "total_ram"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_device_class = SensorDeviceClass.DATA_SIZE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_native_unit_of_measurement = UnitOfInformation.GIBIBYTES
    _attr_icon = "mdi:memory"

    @property
    def native_value(self):
        ram_bytes = self.coordinator.data.get("system_info", {}).get(
            "total_ram_bytes", 0
        )
        return round(ram_bytes / (1024**3), 2) if ram_bytes else 0


class DaemonVersionSensor(FrameworkEntity, SensorEntity):
    """Daemon version sensor."""

    _attr_name = "Daemon Version"
    _attr_unique_id = "daemon_version"
    _attr_entity_category = EntityCategory.DIAGNOSTIC
    _attr_icon = "mdi:power-plug"

    @property
    def native_value(self):
        return self.coordinator.data.get("system_info", {}).get(
            "daemon_version", "Unknown"
        )
