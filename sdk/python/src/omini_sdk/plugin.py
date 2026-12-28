"""Plugin runtime: reads the core's request from stdin and answers on stdout.

A plugin registers its functions and calls ``plugin.run()``::

    from omini_sdk import Device, PluginError, plugin

    @plugin.collect
    def collect(cfg):
        return [Device(key="fw", name="fw")]

    @plugin.test
    def test(cfg):
        return "Connected"

    @plugin.apply  # optional: only with ``changes`` in plugin.yaml
    def apply(cfg, change):
        ...  # apply, check, save
        return collect(cfg)

    @plugin.backup  # optional: only with ``backup: true`` in plugin.yaml
    def backup(cfg):
        return [ConfigBackup(device="key", format="text", content="...")]

    if __name__ == "__main__":
        plugin.run()

Raise ``PluginError`` with a message for the user (wrong key, host
unreachable); any other exception is reported as an unexpected error and its
traceback goes to the log (stderr).
"""

from __future__ import annotations

import json
import logging
import math
import sys
import traceback
from collections.abc import Callable, Iterable
from pathlib import Path
from typing import Any, TextIO

from pydantic import ValidationError

from omini_sdk.models import Change, ConfigBackup, Device, PluginRequest

PROTOCOLS = (1,)

log = logging.getLogger("omini.plugin")


class PluginError(Exception):
    """An error the user should read, e.g. "invalid API key"."""


class Config(dict[str, Any]):
    """Values of the plugin's form fields, plus a private state directory."""

    def __init__(self, values: dict[str, Any], state_dir: Path | None = None):
        super().__init__(values)
        self.state_dir = state_dir

    def str(self, key: str, default: str = "") -> str:
        value = self.get(key)
        return value if isinstance(value, str) and value != "" else default

    def bool(self, key: str, default: bool = False) -> bool:
        value = self.get(key)
        return value if isinstance(value, bool) else default

    def int(self, key: str, default: int = 0) -> int:
        value = self.get(key)
        return (
            int(value)
            if isinstance(value, (int, float)) and not isinstance(value, bool)
            else default
        )


CollectFn = Callable[[Config], Iterable[Device | dict[str, Any]]]
TestFn = Callable[[Config], str]
ApplyFn = Callable[[Config, Change], Iterable[Device | dict[str, Any]]]
BackupFn = Callable[[Config], Iterable[ConfigBackup | dict[str, Any]]]


def _devices(items: Iterable[Device | dict[str, Any]]) -> dict[str, Any]:
    devices = [_valid(Device, d, f"devices[{i}]") for i, d in enumerate(items)]
    dumped = [d.model_dump(mode="json", exclude_none=True, by_alias=True) for d in devices]
    return {"devices": _finite(dumped, "devices")}


def _backups(items: Iterable[ConfigBackup | dict[str, Any]]) -> dict[str, Any]:
    backups = [_valid(ConfigBackup, b, f"backups[{i}]") for i, b in enumerate(items)]
    dumped = [b.model_dump(mode="json", exclude_none=True) for b in backups]
    return {"backups": _finite(dumped, "backups")}


class _InvalidData(Exception):
    """What the plugin returned does not fit the schema; the message names the field."""


def _valid(model: Any, item: Any, path: str) -> Any:
    """Validates one returned item, naming the field that does not fit
    ("devices[2].interfaces[0].speed_mbps") so the error says where to look."""
    if isinstance(item, model):
        return item
    try:
        return model.model_validate(_finite(item, path) if isinstance(item, dict) else item)
    except ValidationError as e:
        err = e.errors()[0]
        where = path + "".join(f"[{p}]" if isinstance(p, int) else f".{p}" for p in err["loc"])
        raise _InvalidData(f"the plugin returned invalid data at {where}: {err['msg']}") from e


def _finite(value: Any, path: str) -> Any:
    """Drops the numbers JSON cannot carry (NaN, Infinity: a device that
    answers "NaN" for a reading), each with a warning naming its field, so one
    odd reading costs that value and not the whole answer."""
    if isinstance(value, float) and not math.isfinite(value):
        log.warning("left out %s: %s is not a number JSON can carry", path, value)
        return None
    if isinstance(value, dict):
        out = {}
        for k, v in value.items():
            v = _finite(v, f"{path}.{k}")
            if v is not None:
                out[k] = v
        return out
    if isinstance(value, list):
        return [_finite(v, f"{path}[{i}]") for i, v in enumerate(value)]
    return value


class Plugin:
    def __init__(self) -> None:
        self._collect: CollectFn | None = None
        self._test: TestFn | None = None
        self._apply: ApplyFn | None = None
        self._backup: BackupFn | None = None

    def collect(self, fn: CollectFn) -> CollectFn:
        """Registers the function that returns the devices."""
        self._collect = fn
        return fn

    def test(self, fn: TestFn) -> TestFn:
        """Registers the function that checks the connection and returns a short message."""
        self._test = fn
        return fn

    def apply(self, fn: ApplyFn) -> ApplyFn:
        """Registers the function that applies a change (one of the manifest's
        ``changes``): apply it, read the device again to check it took effect,
        save it to the startup configuration, and return the device as read
        after the change."""
        self._apply = fn
        return fn

    def backup(self, fn: BackupFn) -> BackupFn:
        """Registers the function that returns each device's configuration as
        readable text (``backup: true`` in the manifest): the device's own
        text export where it has one, else its settings as sorted JSON. Omini
        keeps the versions and shows their differences; it never restores
        them. Leave out what the device marks as secret when it can."""
        self._backup = fn
        return fn

    def handle(self, raw: str) -> tuple[dict[str, Any], int]:
        """Answers one request; returns the response and the exit code."""
        try:
            req = PluginRequest.model_validate_json(raw)
        except ValidationError as e:
            return {"error": f"invalid request from Omini: {e.errors()[0]['msg']}"}, 2
        if req.protocol not in PROTOCOLS:
            return {
                "error": f"Omini speaks plugin protocol {req.protocol}, this SDK {list(PROTOCOLS)}"
            }, 2
        cfg = Config(dict(req.config), Path(req.state_dir) if req.state_dir else None)
        action = req.action if isinstance(req.action, str) else req.action.value
        try:
            if action == "collect":
                if self._collect is None:
                    raise PluginError("this plugin has no @plugin.collect function")
                return _devices(self._collect(cfg)), 0
            if action == "apply":
                if self._apply is None:
                    raise PluginError("this plugin has no @plugin.apply function")
                if req.change is None:
                    raise PluginError("no change to apply")
                return _devices(self._apply(cfg, req.change)), 0
            if action == "backup":
                if self._backup is None:
                    raise PluginError("this plugin has no @plugin.backup function")
                return _backups(self._backup(cfg)), 0
            if self._test is None:
                raise PluginError("this plugin has no @plugin.test function")
            return {"message": str(self._test(cfg))}, 0
        except PluginError as e:
            return {"error": str(e)}, 1
        except _InvalidData as e:
            traceback.print_exc(file=sys.stderr)
            return {"error": str(e)}, 1
        except ValidationError as e:
            traceback.print_exc(file=sys.stderr)
            return {"error": f"the plugin returned invalid data: {e.errors()[0]['msg']}"}, 1
        except Exception as e:
            traceback.print_exc(file=sys.stderr)
            return {"error": f"unexpected error: {type(e).__name__}: {e}"}, 1

    def run(self, stdin: TextIO | None = None, stdout: TextIO | None = None) -> None:
        """Reads the request, runs the action, writes the response and exits."""
        logging.basicConfig(
            stream=sys.stderr, level=logging.INFO, format="%(levelname)s %(name)s: %(message)s"
        )
        out = stdout or sys.stdout
        # stdout carries only the answer: anything the plugin or a library
        # prints while it runs goes to the log instead of breaking the JSON.
        real, sys.stdout = sys.stdout, sys.stderr
        try:
            response, code = self.handle((stdin or sys.stdin).read())
        finally:
            sys.stdout = real
        out.write(json.dumps(response, separators=(",", ":"), allow_nan=False) + "\n")
        out.flush()
        sys.exit(code)


plugin = Plugin()
