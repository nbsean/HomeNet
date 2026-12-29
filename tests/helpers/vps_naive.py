# SPDX-License-Identifier: GPL-3.0-or-later
"""Generate real server JSON. Test-only loopback allowances require an isolated network."""
from __future__ import annotations

import base64
from pathlib import Path
import runpy


def naive_config(n, addr, port, crt, key, *, isolated=False):
    module = Path(__file__).resolve().parents[2] / "vps/node-manager/naive.py"
    renderer = runpy.run_path(str(module), init_globals={"base64": base64})
    cfg = renderer["naive_config"](n, addr, port, crt, key)
    if isolated:
        if addr != "127.0.0.1" or {p.name for p in Path("/sys/class/net").iterdir()} != {"lo"}:
            raise ValueError("loopback-only fixture requires an isolated Linux network")
        if n["backend"] == "sing-box":
            cfg["route"]["rules"][-1]["ip_cidr"].remove("127.0.0.0/8")
        else:
            handler = cfg["apps"]["http"]["servers"]["node"]["routes"][0]["handle"][0]
            handler["acl"].insert(0, {"allow": True, "subjects": ["127.0.0.1/32"]})
    return cfg
