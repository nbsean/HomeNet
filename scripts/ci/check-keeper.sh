#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Run only in a disposable network-none Linux build container.
set -eu
keeper=${1:?keeper directory}
out=${2:?package directory}
python3 -B scripts/ci/size_limits.py
. scripts/ci/size-limits.conf
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for arch in amd64 arm64; do
    binary="$keeper/rule-keeper-$arch"
    size=$(stat -c %s "$binary")
    gzip -n -9 -c "$binary" > "$work/$arch.gz"
    echo "KEEPER $arch: $size B raw, $(stat -c %s "$work/$arch.gz") B simulated gzip transport"
    if [ "$size" -ge "$KEEPER_WARN_BYTES" ]; then
        echo "::warning::Reassess optional keeper $arch at $KEEPER_WARN_BYTES bytes"
    fi
done
# Exercise the actual bound package and the separately built tool. No SDK,
# installed router files, live service manager, or remote inputs.
python3 -B scripts/packages/build.py program "$out" "$work/homenet"
chmod 700 "$work/homenet"
python3 -B tests/public_switch_linux.py "$work/homenet" rotate "$keeper/rule-keeper-amd64"
