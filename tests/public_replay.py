# SPDX-License-Identifier: GPL-3.0-or-later
"""Offline projection and watch CLI adapters for synthetic fixtures."""
from __future__ import annotations
from pathlib import Path
import tempfile

from scripts.public_rules.export import catalog, export
from scripts.public_rules.local_index import project_locked, receipt_digest
from scripts.public_rules.match import digest
from scripts.public_rules.pack import capture, open_lock
from scripts.public_rules.stage import stage_locked


def observe(argv):
    from scripts.public_rules import watch

    with tempfile.TemporaryDirectory() as tmp:
        path, sha = export(Path(tmp)/"input")
        return watch.main(["--public-input", str(path), sha, *argv])
