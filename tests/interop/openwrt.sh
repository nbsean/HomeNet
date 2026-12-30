#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Only inside a disposable OpenWrt rootfs with Docker --network none.
set -eu
[ -f /.dockerenv ] && [ "${HN_ISOLATED:-}" = 1 ] && [ ! -e /sys/class/net/eth0 ] || exit 2
mkdir -p /var/run/ubus /var/lock /var/opkg-lists
ubusd >/dev/null 2>&1 &
sleep 1
opkg install /packages/homenet_*_x86_64.ipk /packages/luci-app-homenet_*_all.ipk >/dev/null 2>&1
[ ! -e /www/luci-static/resources/homenet-web/index.html ]
opkg install /packages/homenet-web_*_all.ipk >/dev/null 2>&1
test -s /usr/lib/lua/luci/view/homenet/overview.htm
test -s /www/luci-static/resources/homenet-web/index.html
# All accounts are ephemeral. No login secret or session id goes to stdout.
pw=$(head -c 24 /dev/urandom | sha256sum | cut -c1-32)
printf '%s\n%s\n' "$pw" "$pw" | passwd root >/dev/null 2>&1
umask 077
printf '%s' "$pw" >/tmp/qa-password
for group in homenet-web luci-app-homenet; do
  for role in read diag admin; do
    {
      echo 'config login'
      echo " option username '$group-$role'"
      echo ' option password "$p$root"'
      echo " list read '$group'"
      if [ "$role" != read ]; then echo " list write '$group-diag'"; fi
      if [ "$role" = admin ]; then echo " list write '$group-admin'"; fi
    } >>/etc/config/rpcd
  done
done
if ! ubus list | grep -qx system; then
  test ! -e /usr/libexec/rpcd/system
  cp /qa/board.sh /usr/libexec/rpcd/system
  chmod 755 /usr/libexec/rpcd/system
fi
rpcd >/dev/null 2>&1 &
sleep 2
ubus list homenet | grep -qx homenet
uhttpd -h /www -p 127.0.0.1:8081 -u /ubus -x /cgi-bin
uhttpd -h /usr/share/homenet/www -p 127.0.0.1:8090 -u /ubus
touch /tmp/ready
exec sleep 3600
