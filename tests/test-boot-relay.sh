#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
set -eu
cd "$(dirname "$0")/.."
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
sed -e "s|/root/openclash_backups|$root|g" -e "s|/etc/homenet|$root|g" \
 -e "s|/var/run|$root/run|g" \
 -e "s|/proc/|$root/|g" -e "s|/etc/openclash/core/clash_meta|$root/core|g" \
 -e 's|/usr/bin/homenet|mock_app|g' packaging/homenet/recover.init >"$root/init"
. "$root/init"
mock_app() {
 echo "$1" >>"$root/out"
 [ "$mode" != blocked ] && [ "$mode" != declined ]
}
logger() { :; }
pidof() { [ "$mode" != missing ] && echo 12; }
sleep() {
 echo tick >>"$root/ticks"
 if [ "$mode" = replaced ] && [ "$ready" = 2 ]; then statline 2; fi
 if [ "$mode" = retired ] && [ "$ready" = 2 ]; then : >"$root/adopt-active"; fi
}
concurrent() { boot; boot; boot; boot; }
statline() { awk -v n="$1" 'BEGIN { $22=n;print }' | sed 's/ /x /g' >"$root/12/stat"; }
run() {
 mode=$1
 : >"$root/out"
 : >"$root/ticks"
 ready=0
 statline 1
 rc=0
 "$2" || rc=$?
 if [ "$mode" = blocked ]; then [ "$rc" = 1 ]; else [ "$rc" = 0 ]; fi
 wait
 [ "$(cat "$root/out")" = "$3" ]
 ticks=$(wc -l <"$root/ticks")
 [ "$ticks" -ge "$4" ] && [ "$ticks" -le "${5:-$4}" ] || exit 1
 echo "pass $1"
}
mkdir "$root/12"
touch "$root/core"
ln -s "$root/core" "$root/12/exe"
echo 'MemAvailable: 32768 kB' >"$root/meminfo"
run unowned boot "" 0
echo ref >"$root/adopt-active"
run install start "" 0
run missing boot "" 40
run replaced boot "" 3
run retired boot "" 6
echo ref >"$root/adopt-active"
echo 'MemAvailable: 24575 kB' >"$root/meminfo"
run pressure boot "" 40
echo 'MemAvailable: 24576 kB' >"$root/meminfo"
mkdir "$root/.cfg-txn"
run blocked boot __cfg-recover 0
rmdir "$root/.cfg-txn"

# Ineligible attempts above must leave the boot allowance available.
once="$root/run/homenet-boot-relay.once"
run ready boot __boot-relay 6
case "$(ls -ld "$once")" in drwx------*) ;; *) exit 1;; esac
run repeated boot "" 0
mkdir "$root/.cfg-done"
run recovery boot __cfg-recover 0
rmdir "$root/.cfg-done"

# New boots replace volatile storage. At most one of four workers can win.
mv "$root/run" "$root/previous"
run parallel concurrent __boot-relay 6 24
mv "$root/run" "$root/parallel"
# A declined CLI call still counts.
run declined boot __boot-relay 6
run after_decline boot "" 0
mv "$root/run" "$root/declined"
mkdir "$root/run"
ln -s "$root/missing" "$once"
run occupied boot "" 0
[ -L "$once" ] && [ ! -e "$root/missing" ] || exit 1
