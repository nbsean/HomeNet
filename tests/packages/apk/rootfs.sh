#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Run only in the disposable no-network official rootfs. No procd assertions here.
set -eu
cd /tmp
mkdir -p /var/lock /var/run /tmp/state /tmp/etc /tmp/log /tmp/empty
keys_dir=/keys
. /src/scripts/packages/apk/install.sh
ARCH=$(detect_arch)
ASSET_VERSION=$(cat /src/VERSION)
TMPDIR=/tmp
set_package_names
(cd /packages && sha256sum -c sha256sums)
# Exercise the distributed bundle reader with the real BusyBox tar and APKs.
sed -n '/^copy_local() {/,/^CONFIG_FILES=/p' /packages/install-openwrt.sh > /tmp/helpers.sh
. /tmp/helpers.sh
OFFLINE=/packages
cp /packages/sha256sums .
stage_bundle "$ASSET_VERSION" "$TMPDIR/sha256sums" "$OFFLINE" "$TMPDIR" "$TMPDIR/selected.sha256" \
  "$PKG_CORE" "$PKG_WEB" "$PKG_LUCI" "$PKG_ACCESS"
target_inventory
sha256sum -c selected.sha256
for f in /tmp/*.tar /tmp/bundle.*; do [ ! -e "$f" ] || exit 1; done
for f in "$PKG_CORE" "$PKG_WEB" "$PKG_LUCI" "$PKG_ACCESS"; do
  if apk --no-network --repositories-file /dev/null --keys-dir /tmp/empty verify "./$f" >/dev/null 2>&1; then
    echo 'Unknown signer accepted' >&2; exit 1
  fi
  apk_local verify "./$f"
done
set -- "$PKG_CORE" "$PKG_WEB" "$PKG_LUCI"
cp "$PKG_CORE" invalid.apk
printf damage | dd of=invalid.apk conv=notrunc bs=1 seek=128 2>/dev/null
if apk_local verify ./invalid.apk >/dev/null 2>&1; then exit 1; fi
for v in '1.0.0_rc3-r1 1.0.0_rc4-r1' '1.0.0_rc4-r1 1.0.0_rc4-r2' '1.0.0_rc4-r2 1.0.0-r1';do
  [ "$(apk version -t "${v% *}" "${v#* }")" = '<' ]
done
for name in homenet homenet-web luci-app-homenet homenet-access; do
  missing=$(pkg_status "$name") || exit 1
  [ -z "$missing" ] || exit 1
done
if [ -d /previous ]; then
  apk_local add /previous/homenet-[0-9]*-x86_64.apk /previous/homenet-web-*-noarch.apk /previous/luci-*-noarch.apk
  [ "$(apk version -t "$(pkg_status homenet)" "$native_version")" = '<' ]
fi
preflight_versions "$@"
simulate "$@"
commit_packages "$@"
cmp /src/packaging/apk/keys/homenet.pub /etc/homenet/keys.d/homenet.pub
for f do check_target "$f"; done
[ "$(pkg_status homenet)" = "$native_version" ]
[ "$(echo '{}' | /usr/libexec/rpcd/homenet call status | jsonfilter -e '@.homenet_version')" = "$native_version" ]
preflight_versions "$@"
p=/usr/share/homenet/www/index.html
cp "$p" saved
printf x >>"$p"
if preflight_versions "$@"; then echo 'Reinstall accepted modified payload'; exit 1; fi
cat saved >"$p"
preflight_versions "$@"
printf '\n# retained\n' >> /etc/config/homenet_web
apk_local del luci-app-homenet homenet-web homenet
missing=$(pkg_status homenet) || exit 1
[ -z "$missing" ]
test ! -e /usr/bin/homenet
test ! -L /usr/libexec/rpcd/homenet
test ! -L /www/luci-static/resources/homenet
if ! grep -qx '# retained' /etc/config/homenet_web; then
  grep -qx '# retained' /etc/config/homenet_web.apk-save
fi
echo 'Native package lifecycle passed'
