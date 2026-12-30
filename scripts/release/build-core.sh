#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Run at the repository root. Keep runtime optimizations on both router architectures.
set -eu
arch=${1:?expected arm64 or amd64}
out=${2:?expected output path}
case "$arch" in arm64|amd64) ;; *) exit 2 ;; esac
version=${3:-}
# A fixed fourth argument selects the optional, separately distributed tool.
# Only the main program carries the companion package bindings.
case "${4:-core}" in
  core) target=./cmd/homenet ;;
  keeper) target=./cmd/homenet-keeper; unset ACCESS_PACKAGE_PINS ;;
  *) exit 2 ;;
esac
ldflags="-s -w"
export CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOAMD64=v1
# Compiler tuning flags are toolchain-specific. Keep the portable build
# for other Go versions supported by go.mod.
case "$(go env GOVERSION)" in
  go1.26.*)
    # Pack x86 instructions without inter-function padding. Keep v1, the
    # default ELF page alignment and runtime inlining on both targets.
    # Keep a small runtime inline budget on both platforms. A wider
    # budget duplicates code and stack metadata on short-lived RPCs.
    if [ "$arch" = amd64 ]; then
        ldflags="$ldflags -funcalign=1"
    fi
    export GOEXPERIMENT=newinliner
    # Only the short-lived amd64 router CLI needs the smaller classic
    # collector. Keep the optional keeper and ARM64 on the default GC.
    if [ "$arch" = amd64 ] && [ "$target" = ./cmd/homenet ]; then
        export GOEXPERIMENT=newinliner,nogreenteagc
    fi
    shape=-d=maxshapelen=42,variablemakethreshold=0
    set -- "-gcflags=all=-l $shape" \
        "-gcflags=runtime=$shape,inlfuncswithclosures=0,inlbudgetslack=-68" \
        "-gcflags=regexp/syntax=$shape,inlbudgetslack=-68"
    # Keep selected library fast paths while limiting duplicated call sites.
    for pkg in compress/... archive/tar bytes errors internal/reflectlite net/netip internal/strconv \
        encoding/binary sync path/filepath regexp internal/poll sort \
        encoding/base64 encoding/hex slices unicode math/bits unique internal/oserror internal/abi reflect \
        internal/byteorder internal/fmtsort sync/atomic os/... internal/bytealg internal/cpu \
        internal/runtime/syscall/... math/rand/v2 math/rand math io \
        internal/filepathlite internal/syscall/... io/fs internal/godebug internal/bisect net/url math/big; do
        set -- "$@" "-gcflags=$pkg=$shape,inlbudgetslack=-48"
    done
    if [ "$arch" = arm64 ]; then
        set -- "$@" "-gcflags=strconv=$shape" "-gcflags=crypto/...=$shape,inlbudgetslack=-48" "-gcflags=internal/runtime/gc/...=$shape"
    else
        set -- "$@" "-gcflags=crypto/internal/fips140/...=$shape"
    fi
    ;;
  *) set -- -gcflags=all=-l -gcflags=runtime= ;;
esac
if [ -n "$version" ]; then ldflags="$ldflags -X main.version=$version"; fi
if [ -n "${ACCESS_PACKAGE_PINS:-}" ]; then
    ldflags="$ldflags -X github.com/nbsean/HomeNet/internal/surface.accessPins=$ACCESS_PACKAGE_PINS"
fi
exec go build -trimpath -buildvcs=false "$@" -ldflags="$ldflags" -o "$out" "$target"
