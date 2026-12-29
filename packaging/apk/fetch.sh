#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Run before entering the offline build. Only the pinned host tools are used.
set -eu
lock=$(cd "$(dirname "$0")" && pwd)/toolchain.lock
mkdir -p "$1"
cd "$1"
read -r hash name < "$lock"
if ! [ -f "$name" ]; then
    curl --fail --silent --show-error --location --proto '=https' --retry 3 \
        "https://downloads.openwrt.org/releases/25.12.7/targets/x86/64/$name" -o "$name"
fi
printf '%s  %s\n' "$hash" "$name" | sha256sum -c -
tail -n +2 "$lock" | while read -r _ file; do
    printf '%s/staging_dir/host/%s\n' "${name%.tar.zst}" "$file"
done > tools.txt
tar --zstd -xf "$name" --strip-components=3 -T tools.txt
sha256sum -c "$lock"
bin/apk --version | grep -F 'apk-tools 3.0.5,'
