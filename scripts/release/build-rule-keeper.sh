#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Optional offline tool. Run at the source root. No dependency fetch.
set -eu
out=${1:?expected local output directory}
export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOFLAGS="${GOFLAGS:-} -mod=readonly"
mkdir -p "$out"
for arch in amd64 arm64; do
 sh scripts/release/build-core.sh "$arch" "$out/rule-keeper-$arch" "" keeper
done
(cd "$out"; wc -c rule-keeper-amd64 rule-keeper-arm64
 sha256sum rule-keeper-amd64 rule-keeper-arm64 > keeper.sha256
 sha256sum -c keeper.sha256)
