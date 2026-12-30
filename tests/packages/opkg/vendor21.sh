# shellcheck shell=sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Synthetic QWRT 21.02 profile. Sourced in a subshell of test_installer.sh.
# The architecture list models a vendor build, not a hardware inventory.
jd="$work/vendor21-$previous_rc"
mkdir -p "$jd/old" "$jd/new" "$jd/recovery"
cp -R "$work/bin" "$work/root" "$jd/"
export FIXTURE="$jd" PATH="$jd/bin:$PATH" MODE=vendor
cd "$jd"
trap 'echo "21.02 vendor BusyBox failed (MODE=$MODE)" >&2; if [ -f log ]; then cat log >&2; fi' EXIT
touch offline events root/usr/lib/opkg/status
printf "DISTRIB_ID='QWRT'\nDISTRIB_RELEASE='21.02'\n" > root/etc/openwrt_release
echo 'MemAvailable: 25088 kB' > meminfo  # compact per-member reader
cp "$work/data/usr/homenet-web" "$work/data/usr/luci-app-homenet" root/usr/
ln -s /usr/bin/homenet "root$rpc"
for tool in ubus jsonfilter; do
  printf '%s\n' '#!/bin/sh' 'cat "$FIXTURE/version"' > "bin/$tool"
done
cat > bin/opkg <<'EOF'
#!/bin/sh
set -eu
echo "$*" >> "$FIXTURE/calls"
for arg do case "$arg" in --force-*) exit 95 ;; esac; done
case "$1" in
  print-architecture) cat "$FIXTURE/arch" ;;
  status)
    case "$2" in
      homenet-access) exit 0 ;;
      homenet|homenet-web|luci-app-homenet) echo "Version: $(cat "$FIXTURE/version")" ;;
      luci-base|uhttpd|uhttpd-mod-ubus|rpcd) : ;;
      *) exit 1 ;;
    esac
    echo 'Status: install user installed' ;;
  compare-versions) [ "$2 $3 $4" = "$(cat "$FIXTURE/version") < 1.0.0~rc10-1" ] && [ "$2" != 1.0.0-1 ] ;;
  --noaction) [ "$2" = install ] ;;
  install)
    [ "$#" = 4 ]
    shift
    for pkg do cmp "$pkg" "$FIXTURE/new/${pkg##*/}"; done
    if [ "$MODE" = fail ]; then
      echo partial > "$FIXTURE/root/usr/homenet"
      exit 1
    fi
    tar -xzOf "$1" ./data.tar.gz | tar -xzO ./usr/homenet > "$FIXTURE/root/usr/homenet"
    echo '1.0.0~rc10-1' > "$FIXTURE/version" ;;
  *) exit 1 ;;
esac
EOF

arch=aarch64_cortex-a53
printf 'arch all 1\narch noarch 1\narch mips_unknown 10\n' > arch
run_jd() { "$BUSYBOX" ash "$installer" "$@" > log 2>&1; }
if run_jd --version v1.0.0-rc.10 --dry-run; then exit 1; fi
grep -q 'unsupported router architecture' log
[ "$(cat calls)" = print-architecture ]
printf 'arch all 1\narch aarch64_generic 10\narch %s 20\n' "$arch" > arch
run_jd --version v1.0.0-rc.10 --dry-run
grep -Fxq "  - homenet_1.0.0-rc.10-1_$arch.ipk" log

# BusyBox tar applies -C to every member. Stage both under the same root.
mkdir -p ".${rpc%/*}"
cp -P "$work/data$rpc" ".$rpc"
for rc in "$previous_rc" 10; do
  if [ "$rc" = "$previous_rc" ]; then dest=old; else dest=new; fi
  for pkg in homenet homenet-web luci-app-homenet; do
    cpu=all
    if [ "$pkg" = homenet ]; then cpu=$arch; fi
    tar -xzOf "$work/assets/${pkg}_9.8.7-1_"*.ipk ./control.tar.gz | tar -xzO ./control |
      sed "s/9.8.7-1/1.0.0~rc$rc-1/;s/9.0.0/1.0.0~rc$rc/;s/x86_64/$cpu/" > control
    tar -czf control.tar.gz ./control
    if [ "$pkg" = homenet ]; then
      echo "core-rc$rc" > usr/homenet
      tar -czf data.tar.gz ./usr/homenet ".$rpc"
    else
      tar -xzOf "$work/assets/${pkg}_9.8.7-1_all.ipk" ./data.tar.gz > data.tar.gz
    fi
    tar -czf "$dest/${pkg}_1.0.0-rc.$rc-1_$cpu.ipk" ./control.tar.gz ./data.tar.gz
  done
  (cd "$dest" && sha256sum *.ipk > sha256sums)
done
echo "core-rc$previous_rc" > root/usr/homenet
# The previous release is loose. Only the new release has a transport archive.
(
  cd new
  archive="homenet-v1.0.0-rc.10-openwrt-ipk-$arch.tar"
  echo unselected > "homenet-access_1.0.0-rc.10-1_$arch.ipk"
  sha256sum *.ipk > sha256sums
  tar -cf "$archive" *.ipk sha256sums
  sha256sum "$archive" > sha256sums
)
old=$(sha256sum old/sha256sums)
new=$(sha256sum new/sha256sums)
set -- --version v1.0.0-rc.10 --offline "$jd/new" "${new%% *}"
echo '1.0.0-1' > version
if run_jd "$@"; then exit 1; fi
grep -Fq 'version comparison failed (1.0.0-1 -> 1.0.0~rc10-1' log
echo "1.0.0~rc$previous_rc-1" > version
MODE=tight
if run_jd "$@"; then exit 1; fi
grep -q 'need 2060 KiB writable, 2059 KiB available' log
MODE=vendor
run_jd "$@" --protect "$jd/recovery" --previous "$jd/old" "${old%% *}" --prepare-only
dir=$(sed -n 's/^Recovery directory: //p' log)
pin=$(sed -n 's/^Resume SHA256: //p' log)
[ "${#pin}" = 64 ] && grep -qx prepared "$dir/phase" || exit 1
grep -Fxq "compare-versions 1.0.0~rc$previous_rc-1 < 1.0.0~rc10-1" calls
if grep -q '^install ' calls; then exit 1; fi
MODE=fail
if run_jd "$@" --resume "$dir" "$pin"; then exit 1; fi
grep -qx installing "$dir/phase"
grep -qx partial root/usr/homenet
if run_jd --check-rollback "$dir" "$pin"; then exit 1; fi
grep -q 'installed files or hooks do not match' log
# Manual recovery on the synthetic root only, using the independently saved pin.
[ "$(sha256sum "$dir/sha256sums" | cut -d ' ' -f1)" = "$pin" ]
(cd "$dir" && sha256sum -c sha256sums >/dev/null)
tar -xzOf "$dir/homenet_1.0.0-rc.$previous_rc-1_$arch.ipk" ./data.tar.gz |
  tar -xzO ./usr/homenet > root/usr/homenet
grep -qx "core-rc$previous_rc" root/usr/homenet
MODE=vendor
run_jd --check-rollback "$dir" "$pin"
run_jd "$@" --resume "$dir" "$pin"
grep -qx verified "$dir/phase"
grep -qx core-rc10 root/usr/homenet
grep -qx customized root/etc/config/homenet_web
[ "$(grep -c '^install ' calls)" = 2 ]
if grep -q -- '--force-' calls || [ -s events ]; then exit 1; fi
trap - EXIT
echo "21.02 vendor BusyBox: loose rc.$previous_rc recovery and offline bundle resume passed"
