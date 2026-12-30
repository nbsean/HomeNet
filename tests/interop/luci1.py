#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Render the installed LuCI 1 card with Route A's authorized public fields."""
from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

# Use the harness from the separately reviewed HomeNet-web checkout.
web = Path(os.environ["HN_WEB_SOURCE"]).resolve(strict=True)
sys.path.insert(0, str(web / "tests"))
from test_luci1_views_lua import compile_template, HARNESS, LUA, SID


def literal(value):
    if isinstance(value, dict):
        return "{" + ",".join("[" + literal(k) + "]=" + literal(v) for k, v in value.items()) + "}"
    if isinstance(value, str):
        return '"' + "".join("\\%03d" % b for b in value.encode()) + '"'
    if type(value) in (int, bool):
        return json.dumps(value)
    raise ValueError("Unexpected projection type")


def render(template, projection):
    data = json.loads(projection.read_bytes())
    at = "local function ubus(obj, method, data)"
    harness = HARNESS.replace(at, "DATA = " + literal(data) + "\nWEB.authorized = DATA.web_config\n" + at)
    with tempfile.TemporaryDirectory() as tmp:
        page = Path(tmp) / "overview.lua"
        page.write_text(compile_template(template.read_text(encoding="utf-8")), encoding="utf-8")
        result = subprocess.run([LUA, "-", page, "authorized", SID], input=harness, text=True,
                                capture_output=True, check=True)
        html = result.stdout.split("BEGIN_PAGE\n")[1]
        if ('id="hn-web-form"' not in html or 'data-port="8090"' not in html
                or SID in result.stdout + result.stderr):
            raise ValueError("Unexpected installed LuCI 1 card")
        print("LuCI 1 installed template and Route A projection passed")


if __name__ == "__main__":
    render(Path(sys.argv[1]), Path(sys.argv[2]))
