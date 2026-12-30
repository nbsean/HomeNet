#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Runs on build hosts only. Both ordinary and companion-bound binaries.
set -eu
python3 -B "$(dirname "$0")/size_limits.py"
. "$(dirname "$0")/size-limits.conf"
case "$1" in
  amd64) warn=$GO_BIN_WARN_AMD64 ;;
  arm64) warn=$GO_BIN_WARN_ARM64 ;;
  *) exit 1 ;;
esac
[ "$2" -gt 0 ] && [ "$2" -le "$GO_BIN_HARD" ] || {
  echo "FAIL: linux/$1 stripped size $2 B outside 1..$GO_BIN_HARD B"
  exit 1
}
[ "$2" -le "$warn" ] || echo "::warning::linux/$1 stripped $2 B exceeds the warning line $warn B"
free=$((GO_BIN_HARD - $2))
[ "$1" != amd64 ] || [ "$free" -ge "$WARN_FREE_BYTES" ] || echo "::warning::x86_64 size headroom $free bytes"
