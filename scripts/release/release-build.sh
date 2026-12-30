#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Invoke twice on separate source trees with the same epoch and signature inputs.
set -eu
export SOURCE_DATE_EPOCH=$3 CGO_ENABLED=0 GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=readonly TZ=UTC LC_ALL=C
export PYTHONDONTWRITEBYTECODE=1
umask 022
mkdir -p "$2"
out=$(cd "$2" && pwd)
cd "$1"
go mod verify > "$out/mod-verify.txt" 2>&1
b=$(mktemp -d)
trap 'rm -rf "$b"' EXIT
export HN_UNSIGNED_PROOF="$out/unsigned.txt"
: > "$HN_UNSIGNED_PROOF"
# Freeze the final, verified companion bytes before the core linker runs.
access_pins=$(python3 scripts/packages/build.py access "$out" "$b")
case "${HN_UNSIGNED_STAGE:-}" in
  access) exit 0 ;;
  remaining|'') ;;
  *) exit 1 ;;
esac
test -n "$access_pins"
# Each isolated build prepares its own input. An explicitly provided stage
# must already be complete and match this source tree.
if [ -z "${HN_GENERATED_ROOT+x}" ]; then
  export HN_GENERATED_ROOT="$b/generated"
  python3 -B scripts/release/prepare.py --source-root "$PWD" --output-root "$HN_GENERATED_ROOT"
fi
python3 -B scripts/release/release-version.py --check
for a in arm64 amd64; do
  ACCESS_PACKAGE_PINS="$access_pins" sh scripts/release/build-core.sh "$a" "$b/homenet-$a"
  sh scripts/ci/check-core-size.sh "$a" "$(stat -c %s "$b/homenet-$a")"
  GOOS=linux GOARCH=$a GOAMD64=v1 go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$out/homenet-serve_linux_$a" ./cmd/homenet-serve
  GOOS=linux GOARCH=$a go list -buildvcs=false -deps ./cmd/homenet > "$b/deps"
  grep -v '\.' "$b/deps" | grep -v '^vendor/' | sort > "$out/stdlib-$a.txt"
done
cp LICENSE THIRD_PARTY_NOTICES.md "$out/"
(cd "$b" && stat -c '%n %s' homenet-arm64 homenet-amd64 && sha256sum homenet-arm64 homenet-amd64) > "$out/router-binaries.txt"
go version > "$out/go-version.txt"
python3 scripts/packages/build.py remaining "$out" "$b"
