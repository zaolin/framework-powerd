"""The Framework Power Daemon integration."""

import asyncio
import logging
from datetime import datetime, timedelta, timezone

import aiohttp

from homeassistant.components import persistent_notification
from homeassistant.config_entries import ConfigEntry
from homeassistant.const import CONF_HOST, CONF_PORT, CONF_TOKEN, Platform
from homeassistant.core import HomeAssistant, callback
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.update_coordinator import (
    CoordinatorEntity,
    DataUpdateCoordinator,
    UpdateFailed,
)

from .const import DOMAIN, CONF_NOTIFY_SERVICE, FAN_MODES, LED_MODES, NPU_POWER_MODES

SERVICE_SET_MODE = "set_mode"
SERVICE_RESET_IDLE = "reset_idle"
SERVICE_REFRESH = "refresh"
SERVICE_SET_CONFIG = "set_config"

_LOGGER = logging.getLogger(__name__)

PLATFORMS: list[Platform] = [
    Platform.SENSOR,
    Platform.BINARY_SENSOR,
    Platform.SELECT,
    Platform.BUTTON,
    Platform.NUMBER,
    Platform.SWITCH,
]


async def _async_register_services(hass: HomeAssistant) -> None:
    """Register integration services once."""
    if hass.services.has_service(DOMAIN, SERVICE_SET_MODE):
        return

    def _coordinators() -> list["FrameworkPowerCoordinator"]:
        return [
            coordinator
            for coordinator in hass.data.get(DOMAIN, {}).values()
            if isinstance(coordinator, FrameworkPowerCoordinator)
        ]

    async def _async_set_mode(call) -> None:
        mode = call.data.get("mode")
        for coordinator in _coordinators():
            await coordinator.async_set_mode(mode)

    async def _async_reset_idle(call) -> None:
        for coordinator in _coordinators():
            await coordinator.async_reset_idle()

    async def _async_refresh(call) -> None:
        for coordinator in _coordinators():
            await coordinator.async_request_refresh()

    async def _async_set_config(call) -> None:
        config = call.data.get("config") or {}
        for coordinator in _coordinators():
            await coordinator.async_update_config(config)

    hass.services.async_register(DOMAIN, SERVICE_SET_MODE, _async_set_mode)
    hass.services.async_register(DOMAIN, SERVICE_RESET_IDLE, _async_reset_idle)
    hass.services.async_register(DOMAIN, SERVICE_REFRESH, _async_refresh)
    hass.services.async_register(DOMAIN, SERVICE_SET_CONFIG, _async_set_config)


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry) -> bool:
    """Set up Framework Power Daemon from a config entry."""

    host = entry.data[CONF_HOST]
    port = entry.data[CONF_PORT]
    token = entry.data.get(CONF_TOKEN)
    notify_service = entry.data.get(CONF_NOTIFY_SERVICE)

    coordinator = FrameworkPowerCoordinator(hass, host, port, token, notify_service)

    await coordinator.async_config_entry_first_refresh()

    hass.data.setdefault(DOMAIN, {})
    hass.data[DOMAIN][entry.entry_id] = coordinator

    await _async_register_services(hass)

    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)

    return True


async def async_unload_entry(hass: HomeAssistant, entry: ConfigEntry) -> bool:
    """Unload a config entry."""
    if unload_ok := await hass.config_entries.async_unload_platforms(entry, PLATFORMS):
        coordinator = hass.data[DOMAIN].get(entry.entry_id)
        if coordinator is not None:
            coordinator.shutdown_dynamic_registrar()
        hass.data[DOMAIN].pop(entry.entry_id)
        if not hass.data[DOMAIN]:
            for service in (
                SERVICE_SET_MODE,
                SERVICE_RESET_IDLE,
                SERVICE_REFRESH,
                SERVICE_SET_CONFIG,
            ):
                hass.services.async_remove(DOMAIN, service)

    return unload_ok


class FrameworkPowerCoordinator(DataUpdateCoordinator):
    """Class to manage fetching data from the API."""

    def __init__(self, hass, host, port, token, notify_service=None):
        """Initialize."""
        self.host = host
        self.port = port
        self.token = token
        self.notify_service = notify_service
        self.base_url = f"http://{host}:{port}"
        self.headers = {}
        if token:
            self.headers["Authorization"] = f"Bearer {token}"

        # A11: dynamic entity registration. Platforms register factories here;
        # each factory returns a list of entities to add on the update where it
        # first becomes applicable, or an empty list to keep waiting. Once a
        # factory yields entities it is removed so it isn't called again.
        self._entity_factories: list[tuple[callable, bool, bool]] = []
        self._dynamic_unsub = None

        # Alert notifications: deduplicate per alert key and keep a cooldown
        # so a persistent warning does not spam the phone every poll cycle.
        self._notified_alerts: dict[str, datetime] = {}
        self._notify_cooldown = timedelta(hours=6)

        super().__init__(
            hass,
            _LOGGER,
            name=DOMAIN,
            update_interval=timedelta(seconds=10),
        )

    def register_entity_factory(
        self, factory: callable, persistent: bool = False
    ) -> None:
        """Register a dynamic entity factory.

        factory is called with (self) after each successful update and must
        return a list of entity instances to add, or an empty list to keep
        waiting. A one-shot factory is removed once it returns a non-empty
        list. A persistent factory keeps running and is expected to return only
        entities that have not been added yet, so entities can appear later.
        """
        self._entity_factories.append([factory, False, persistent])

    def attach_dynamic_registrar(self, add_entities_cb: callable) -> None:
        """Attach the update listener that drains pending factories.

        add_entities_cb is the async_add_entities callback from the sensor
        platform's async_setup_entry. It is called with the entities produced
        by any factory that becomes applicable on an update.
        """
        if self._dynamic_unsub is not None:
            return  # already attached

        @callback
        def _on_update():
            if not self.last_update_success or self.data is None:
                return
            pending: list = []
            for entry in self._entity_factories:
                factory, done, persistent = entry
                if done:
                    continue
                try:
                    entities = factory(self) or []
                except Exception:  # pragma: no cover - defensive
                    _LOGGER.exception("dynamic entity factory raised; skipping")
                    entities = []
                if entities:
                    if not persistent:
                        entry[1] = True
                    pending.extend(entities)
            if pending:
                add_entities_cb(pending)

        self._dynamic_unsub = self.async_add_listener(_on_update)

    def shutdown_dynamic_registrar(self) -> None:
        """Detach the update listener (called on unload)."""
        if self._dynamic_unsub is not None:
            self._dynamic_unsub()
            self._dynamic_unsub = None

    async def _async_update_data(self):
        """Fetch data from the daemon."""
        try:
            async with asyncio.timeout(10):
                async with aiohttp.ClientSession() as session:
                    async with session.get(
                        f"{self.base_url}/status", headers=self.headers
                    ) as response:
                        if response.status != 200:
                            raise UpdateFailed(
                                f"Error fetching status: {response.status}"
                            )
                        data = await response.json()
            try:
                await self._process_alerts(data)
            except Exception:  # pragma: no cover - defensive
                _LOGGER.exception("Alert notification failed; continuing")
            return data
        except Exception as err:
            raise UpdateFailed(f"Error communicating with API: {err}")

    async def _async_request(
        self, method: str, path: str, payload: dict | None = None
    ) -> dict:
        """Send a JSON request to the daemon."""
        kwargs = {"json": payload} if payload is not None else {}
        try:
            async with asyncio.timeout(10):
                async with aiohttp.ClientSession() as session:
                    request = getattr(session, method)
                    async with request(
                        f"{self.base_url}{path}", headers=self.headers, **kwargs
                    ) as response:
                        if response.status not in (200, 202):
                            body = await response.text()
                            raise HomeAssistantError(
                                f"Daemon returned {response.status} for {path}: {body}"
                            )
                        return await response.json()
        except HomeAssistantError:
            raise
        except Exception as err:
            raise HomeAssistantError(f"Could not call {path}: {err}") from err

    async def _async_post(self, path: str, payload: dict | None = None) -> dict:
        return await self._async_request("post", path, payload)

    async def async_set_mode(self, mode: str) -> None:
        """Apply the daemon's performance/powersave tunables."""
        if mode not in ("performance", "powersave"):
            raise HomeAssistantError(f"Unsupported mode: {mode}")
        await self._async_post("/mode", {"mode": mode})
        await self.async_request_refresh()

    async def async_set_npu_power_mode(self, mode: str) -> None:
        """Set the AMD XDNA NPU power mode."""
        if mode not in NPU_POWER_MODES:
            raise HomeAssistantError(f"Unsupported NPU power mode: {mode}")
        await self._async_post("/npu/power-mode", {"mode": mode})
        await self.async_request_refresh()

    async def async_set_fan_mode(self, mode: str) -> None:
        """Switch the EC fan between automatic control and the daemon curve."""
        if mode not in FAN_MODES:
            raise HomeAssistantError(f"Unsupported fan mode: {mode}")
        await self._async_post("/fan/mode", {"mode": mode})
        await self.async_request_refresh()

    async def async_set_gpu_fclk_mode(self, mode: str, index=None) -> None:
        """Set the GPU Data Fabric clock to auto, highest or a fixed state."""
        if mode in ("auto", "highest"):
            if index is not None:
                raise HomeAssistantError("index is only valid with fixed FCLK mode")
            payload = {"mode": mode}
        elif mode == "fixed":
            if not isinstance(index, int) or isinstance(index, bool) or index < 0:
                raise HomeAssistantError(
                    "fixed FCLK mode requires a non-negative state"
                )
            payload = {"mode": mode, "state": index}
        else:
            raise HomeAssistantError(f"Unsupported FCLK mode: {mode}")
        await self._async_post("/gpu/fclk-mode", payload)
        await self.async_request_refresh()

    async def async_set_led_mode(self, mode: str) -> None:
        """Set the RGB keyboard effect: off, white or rainbow."""
        if mode not in LED_MODES:
            raise HomeAssistantError(f"Unsupported LED mode: {mode}")
        await self._async_post("/led/mode", {"mode": mode})
        await self.async_request_refresh()

    async def async_update_config(self, config: dict) -> None:
        """Persist a partial configuration update in the daemon."""
        await self._async_request("put", "/config", config)
        await self.async_request_refresh()

    async def async_restart(self) -> None:
        """Ask the daemon to restart gracefully."""
        await self._async_post("/daemon/restart")

    async def async_reset_idle(self) -> None:
        """Reset the daemon idle timer."""
        await self._async_post("/activity")
        await self.async_request_refresh()

    @staticmethod
    def _collect_alerts(data: dict) -> list[tuple[str, str, str, str]]:
        """Extract actionable alerts from the daemon payload.

        Returns (dedup_key, severity, title, message) tuples. Severity is part
        of the key so escalation from warning to critical notifies again.
        """
        alerts: list[tuple[str, str, str, str]] = []

        smartd = data.get("smartd") or {}
        for alert in smartd.get("alerts") or []:
            severity = alert.get("severity") or "warning"
            if severity not in ("warning", "critical"):
                continue
            key = alert.get("id") or f"{alert.get('device')}|{alert.get('fail_type')}"
            device = alert.get("device", "disk")
            message = alert.get("message", "SMART alert")
            alerts.append(
                (
                    f"smartd:{key}:{severity}",
                    severity,
                    f"SMART alert on {device}",
                    message,
                )
            )

        nvme = data.get("nvme") or {}
        for device in nvme.get("devices") or []:
            severity = device.get("health")
            if severity not in ("warning", "critical"):
                continue
            dev = device.get("device", "NVMe")
            issues = "; ".join(device.get("issues") or []) or severity
            model = device.get("model") or "NVMe"
            alerts.append(
                (
                    f"nvme:{dev}:{severity}",
                    severity,
                    f"NVMe health {severity} on {dev}",
                    f"{model} ({dev}): {issues}",
                )
            )

        return alerts

    @staticmethod
    def _parse_notify_service(value: str) -> tuple[str, str]:
        """Return (domain, service) for a configured notify service."""
        value = (value or "").strip()
        if "." in value:
            domain, service = value.split(".", 1)
            return domain or "notify", service
        return "notify", value

    @staticmethod
    def _notification_id(key: str) -> str:
        safe = "".join(ch if ch.isalnum() else "_" for ch in key)
        return f"{DOMAIN}_{safe}"[:120]

    async def _process_alerts(self, data: dict) -> None:
        """Create persistent notifications and optionally call notify.*.

        Alerts are deduplicated per key and severity, with a cooldown. The
        daemon already keeps alerts sticky, so this only fires when a new
        condition (or an escalation) appears.
        """
        now = datetime.now(timezone.utc)
        for key, severity, title, message in self._collect_alerts(data):
            last = self._notified_alerts.get(key)
            if last is not None and now - last < self._notify_cooldown:
                continue
            self._notified_alerts[key] = now

            prefix = "CRITICAL: " if severity == "critical" else "Warning: "
            persistent_notification.async_create(
                self.hass,
                message,
                title=prefix + title,
                notification_id=self._notification_id(key),
            )

            if not self.notify_service:
                notify_service = (data.get("smartd") or {}).get("notify_service")
            else:
                notify_service = self.notify_service
            if not notify_service:
                continue
            domain, service = self._parse_notify_service(notify_service)
            try:
                await self.hass.services.async_call(
                    domain,
                    service,
                    {"title": prefix + title, "message": message},
                    blocking=False,
                )
            except Exception as err:  # pragma: no cover - defensive
                _LOGGER.warning("Could not call %s.%s: %s", domain, service, err)
