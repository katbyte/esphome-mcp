from __future__ import annotations

from dataclasses import dataclass, field
from enum import StrEnum
from typing import Any, Literal, TypedDict

Platform = Literal["esp32", "esp8266"]


OFFLINE_STATE = "offline"


class DeviceState(StrEnum):
    UNKNOWN = "unknown"
    ONLINE = "online"
    OFFLINE = OFFLINE_STATE


@dataclass
class Base:
    name: str


@dataclass
class Runtime(Base):
    state: DeviceState = DeviceState.UNKNOWN
    offline_since: float | None = None
    hidden: tuple[str, ...] | None = field(default=None, metadata={"serialize": "omit"})
    _private: int = 0

    class Config:
        omit_none = True

    def __post_serialize__(self, d: dict[Any, Any]) -> dict[Any, Any]:
        d["offline_seconds"] = d.pop("offline_since")
        return d


@dataclass
class Device(Base):
    runtime: Runtime
    platform: Platform
    labels: list[str] = field(default_factory=list)
    extra: dict[str, int] = field(default_factory=dict)
    parent: "Device | None" = None


class Partial(TypedDict, total=False):
    key: str
