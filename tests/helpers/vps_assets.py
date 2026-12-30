# SPDX-License-Identifier: GPL-3.0-or-later
"""Use the same selected payload as the package builder, including in standalone tests."""
from __future__ import annotations

from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from scripts.release.prepare import manager_path

SCRIPT = manager_path(ROOT)
