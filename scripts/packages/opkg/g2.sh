# SPDX-License-Identifier: GPL-3.0-or-later
# shellcheck shell=bash
. "$ROOT/scripts/packages/opkg/limits.conf"
echo "== gate 6: IPKs - homenet per arch <=$HOMENET_IPK_MAX B (packaging/homenet/build-ipk.sh), luci-app-homenet builds"
WORK="$TMP/ipk"
mkdir -p "$WORK"
# Release filenames use VERSION. Only control metadata uses opkg's ~rc.
ASSET_VER=$(cat VERSION)
PKG_VER=$(python3 scripts/packages/catalog.py sdk legacy | cut -d" " -f1)
PKG_REL=$(python3 scripts/packages/catalog.py sdk legacy | cut -d" " -f2)
[ -n "$PKG_VER" ] && [ -n "$PKG_REL" ] || { echo "FAIL: cannot read homenet version from build-ipk.sh"; exit 1; }
build_ipk() {
  pkgarch="$1"; bin="$2"
  sh packaging/homenet/build-ipk.sh "$pkgarch" "$bin" "$WORK"
  ipk="$WORK/homenet_${ASSET_VER}-${PKG_REL}_${pkgarch}.ipk"
  [ -f "$ipk" ] || { echo "FAIL: $ipk was not built"; exit 1; }
  sz=$(stat -c%s "$ipk")
  echo "$(basename "$ipk") size: $sz bytes"
  [ "$sz" -le "$HOMENET_IPK_MAX" ] || { echo "FAIL: $(basename "$ipk") exceeds $HOMENET_IPK_MAX B"; exit 1; }
}
build_ipk aarch64_cortex-a53 "$ROOT/homenet-arm64"
build_ipk x86_64 "$ROOT/homenet-amd64"
mkdir -p "$TMP/luci-dist"
HN_IPK_DRIVER="$PWD/packaging/opkg/build.sh" sh luci-app-homenet/build-ipk.sh "$TMP/luci-dist"
ls -l "$TMP/luci-dist" "$WORK"/*.ipk
