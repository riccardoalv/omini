"""Captures the demo's data from a running Omini (the devnet: Acme, a
fictional company network) into data.json and icons/, next to this file.

    make devnet                      # in another terminal; let it run a few rounds
    python3 site/demo/capture.py     # or: --url http://127.0.0.1:8093

The demo (the web UI built with VITE_DEMO=1) answers every GET from
data.json; traffic history is drawn from each port's current rate there.
Only run it against the devnet: whatever it reads is published.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

HERE = Path(__file__).resolve().parent

STATIC = [
    "/api/health",
    "/api/integration-types",
    "/api/capabilities",
    "/api/collection",
    "/api/integrations",
    "/api/logs",
    "/api/notifier-types",
    "/api/notifiers",
    "/api/notifier-settings",
    "/api/tokens",
    "/api/topology",
    "/api/inventory",
    "/api/people",
    "/api/change-settings",
    "/api/alert-thresholds",
    "/api/map-settings",
    "/api/plugins",
    "/api/plugins/catalog",
    "/api/plugins/index",
    "/api/plugins/updates",
    "/api/mutes",
    "/api/presence?limit=100",
    "/api/presence?limit=100&first=1",
    "/api/dns-dhcp",
    "/api/vlans",
    "/api/wifi/channels",
    "/api/fix-ip",
    "/api/alerts",
    "/api/alerts?resolved_hours=168",
    *[f"/api/internet?range={r}" for r in ("15m", "1h", "today", "7d", "30d")],
]

# What each device's panel asks for (see web/src/lib/api.ts).
PER_NODE = [
    "/api/nodes/{id}/changes",
    "/api/nodes/{id}/actions",
    "/api/nodes/{id}/backups",
    "/api/nodes/{id}/dns-name",
    "/api/nodes/{id}/web",
    "/api/nodes/{id}/destinations?hours=24",
    "/api/flows?minutes=60&node={id}&limit=30",
    "/api/presence?node={id}&limit=8",
]

# Classifier slugs whose catalog icon has another name (web/src/lib/icons.ts).
CATALOG_NAMES = {
    "homeassistant": "home-assistant",
    "pihole": "pi-hole",
    "adguard": "adguard-home",
    "uptimekuma": "uptime-kuma",
    "paperlessngx": "paperless-ngx",
    "tplink": "tp-link",
    "raspberrypi": "raspberry-pi",
}


def get(base: str, path: str) -> bytes | None:
    try:
        with urllib.request.urlopen(base + path, timeout=30) as r:
            return r.read()
    except urllib.error.HTTPError as e:
        if e.code != 404:
            print(f"  {path}: {e.code}", file=sys.stderr)
        return None


LOCAL_PATH = re.compile(r"/(?:tmp|home|Users)/[^\s\"']*")


def scrub(v):
    """Swaps paths of the machine that ran the devnet (its data folder in
    the log) for /data, as in the Docker image."""
    if isinstance(v, str):
        return LOCAL_PATH.sub("/data", v)
    if isinstance(v, dict):
        return {k: scrub(x) for k, x in v.items()}
    if isinstance(v, list):
        return [scrub(x) for x in v]
    return v


def strings(v, out: set[str]) -> None:
    if isinstance(v, str):
        out.add(v.lower())
    elif isinstance(v, dict):
        for x in v.values():
            strings(x, out)
    elif isinstance(v, list):
        for x in v:
            strings(x, out)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--url", default="http://127.0.0.1:8093")
    base = ap.parse_args().url.rstrip("/")

    data: dict[str, object] = {}
    for p in STATIC:
        if (raw := get(base, p)) is not None:
            data[p] = json.loads(raw)
    topo = data["/api/topology"]["topology"]
    ids = [n["id"] for n in topo["nodes"]]
    paths = [
        t.replace("{id}", urllib.parse.quote(i, safe="")) for i in ids for t in PER_NODE
    ]
    paths += [f"/api/integrations/{i['id']}/runs" for i in data["/api/integrations"]]
    with ThreadPoolExecutor(8) as pool:
        for p, raw in zip(paths, pool.map(lambda p: get(base, p), paths)):
            if raw is not None:
                data[p] = json.loads(raw)

    # Icons: every catalog icon a value of the map could name.
    names = set(json.loads(get(base, "/api/icons") or b"[]"))
    seen: set[str] = set()
    strings(topo, seen)
    wanted = sorted({CATALOG_NAMES.get(s, s) for s in seen} & names)
    icons = HERE / "icons"
    icons.mkdir(exist_ok=True)
    for old in icons.glob("*.svg"):
        old.unlink()
    for n in wanted:
        if (svg := get(base, f"/api/icons/{n}.svg")) is not None:
            (icons / f"{n}.svg").write_bytes(svg)
    data["/api/icons"] = wanted

    out = {
        "captured_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "responses": scrub(data),
    }
    (HERE / "data.json").write_text(json.dumps(out, separators=(",", ":")))
    size = (HERE / "data.json").stat().st_size
    print(f"{len(data)} responses ({size // 1024} KB), {len(wanted)} icons")


if __name__ == "__main__":
    main()
