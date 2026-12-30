"""Drive the native rpcd handler with an isolated UCI fixture."""

from __future__ import annotations

import os
import shlex

from helpers import homenet_bin


def go_binary() -> str:
    if os.environ.get("HOMENET_RPCD_IMPL", "go") != "go":
        raise ValueError("HOMENET_RPCD_IMPL must be go")
    return homenet_bin.go_binary()


def handler_argv(*args: str) -> list[str]:
    return [go_binary(), "__rpcd", *args]


def fake_uci_script(values: dict) -> str:
    """Fake `uci` shim.

    Keeps the original `-q get openclash.config.<key>` branch and adds
    `-q show openclash.config` (single-fork whole-config read used by the go
    backend). Invocations are appended to $FAKE_INVOKE_LOG when set (for the
    fork-count regression gate)."""
    lines = [
        "#!/bin/sh",
        '[ -n "${FAKE_INVOKE_LOG-}" ] && echo uci >> "$FAKE_INVOKE_LOG"',
        'case "${2-}" in',
        "  get)",
        '    case "${3-}" in',
    ]
    for key in ("config_path", "enable", "smart_enable", "core_type", "operation_mode", "mixed_port"):
        val = values.get(key)
        if val is None:
            lines.append(f"      openclash.config.{key}) exit 1 ;;")
        else:
            lines.append(f"      openclash.config.{key}) printf '%s\\n' {shlex.quote(val)} ;;")
    lines += [
        "      *) exit 1 ;;",
        "    esac",
        "    ;;",
        "  show)",
        '    [ "${3-}" = "openclash.config" ] || exit 1',
    ]
    for key in ("config_path", "enable", "smart_enable", "core_type", "operation_mode", "mixed_port"):
        val = values.get(key)
        if val is not None:
            lines.append(f"    printf \"openclash.config.{key}='%s'\\n\" {shlex.quote(val)}")
    lines += [
        "    ;;",
        "  *) exit 1 ;;",
        "esac",
    ]
    return "\n".join(lines) + "\n"
