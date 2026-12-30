#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Rehearse partial Web upgrade and offline rollback in openwrt.sh's disposable root.
set -eu
[ -f /.dockerenv ] && [ "${HN_ISOLATED:-}" = 1 ] && [ ! -e /sys/class/net/eth0 ] && [ -e /tmp/ready ] || exit 2
case "${1:-}" in
  rollback)
    mv /usr/share/homenet/www/api.js /tmp/interrupted-api.js
    [ "$(ubus call homenet web_config | jsonfilter -e '@.present')" = false ]
    packages=/prev ;;
  upgrade) packages=/packages ;;
  *) exit 2 ;;
esac
opkg install --force-reinstall "$packages"/*_all.ipk >/tmp/reinstall.log 2>&1
killall rpcd
sleep 1
rpcd >/dev/null 2>&1 &
sleep 2
[ "$(ubus call homenet web_config | jsonfilter -e '@.present')" = true ]
if [ "$1" = upgrade ]; then cmp /tmp/interrupted-api.js /usr/share/homenet/www/api.js; fi
echo "Web and LuCI $1 ready for session checks"
