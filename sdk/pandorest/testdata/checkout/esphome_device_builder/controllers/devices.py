from typing import Any


class DevicesController:
    @api_command("devices/get")
    async def get(self, *, configuration: str, platform: Platform | str | None = None, **kwargs: Any) -> Device:
        """Get a device."""

    @api_command("devices/partial")
    async def partial(self, **kwargs: Any) -> Partial | None:
        return None

    @api_command("devices/logs")
    async def logs(
        self,
        *,
        configuration: str,
        client: Any = None,
        message_id: str = "",
        **kwargs: Any,
    ) -> None:
        pass

    @api_command("devices/stop")
    async def stop(self, *, client: Any = None, stream_id: str, **kwargs: Any) -> None:
        pass

    @api_command("devices/raw")
    async def raw(self, **kwargs: Any) -> dict:
        return {}


class Builder:
    def __init__(self) -> None:
        self.command_handlers["ping"] = self._cmd_ping

    async def _cmd_ping(self, **kwargs: Any) -> dict[str, bool]:
        return {"pong": True}
