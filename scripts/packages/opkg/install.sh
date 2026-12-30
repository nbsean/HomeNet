# shellcheck shell=sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Legacy packaging, deliberately independent of the native package backend.
pkg_status() { opkg status "$1" 2>/dev/null; }
parse_installed() {
  printf '%s\n' "$package_status" | awk '
    /^Version:/ {versions++; if ($0=="Version: " $2) version=$2}
    /^Status:/ {states++; ready=($0 ~ /^Status: .* installed$/)}
    END {if (versions!=1 || states!=1 || !ready || version=="") exit 1; print version}'
}
# GitHub assets use the tag spelling. Only package metadata and opkg
# comparisons use the tilde, which sorts a candidate before the final build.
opkg_version() {
  printf '%s\n' "$1" | sed 's/-rc[.]/~rc/'
}
detect_arch() {
  if ! command -v opkg >/dev/null 2>&1; then
    echo "ERROR: opkg not found; run this script on an OpenWrt router" >&2
    exit 1
  fi
  archs="$(opkg print-architecture 2>/dev/null | awk '$1 == "arch" { print $2 }')"
  # Pick the most specific supported architecture first.
  for cand in aarch64_cortex-a53_neon-vfpv4 aarch64_cortex-a53 aarch64_generic x86_64; do
    if printf '%s\n' "$archs" | grep -qx "$cand"; then
      printf '%s\n' "$cand"
      return 0
    fi
  done
  echo "ERROR: unsupported router architecture. Detected:" >&2
  printf '%s\n' "$archs" >&2
  echo "Supported: aarch64_cortex-a53, aarch64_cortex-a53_neon-vfpv4, aarch64_generic, x86_64" >&2
  exit 1
}

set_package_names() {
  bundle_format=ipk
  VER=$(opkg_version "$ASSET_VERSION")
  native_version=$VER-1
  CORE_MIN=${VER%%.*}.0.0
  case "$VER" in *~rc*) CORE_MIN=$VER ;; esac
PKG_CORE="homenet_${ASSET_VERSION}-1_${ARCH}.ipk"
PKG_WEB="homenet-web_${ASSET_VERSION}-1_all.ipk"
PKG_LUCI="luci-app-homenet_${ASSET_VERSION}-1_all.ipk"

PKG_ACCESS="homenet-access_${ASSET_VERSION}-1_${ARCH}.ipk"
  install_label='opkg install'
}
pkg_name() { echo "${1%%_*}"; }
simulate() { opkg --noaction install "$@"; }
commit_packages() { opkg install "$@"; }
prior_inventory() { :; }
target_inventory() { :; }
access_old() { opkg status homenet-access 2>/dev/null | grep -Eq '^Depends:.*wireguard-tools'; }
tailscale_ready() { opkg status tailscale 2>/dev/null | grep -q '^Status: .* installed$'; }
access_installed() { opkg status homenet-access 2>/dev/null | grep -q '^Status: .* installed$'; }
web_version_matches() {
      web_state=$(opkg status homenet-web) || return 1
      printf '%s\n' "$web_state" | grep -Fqx "Version: ${VER}-1" || return 1
}
prior_name() {
    case "$name" in homenet|homenet-access) arch="$ARCH.ipk" ;; *) arch=all.ipk ;; esac
    printf '%s\n' "$old" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(~rc[1-9][0-9]*)?-[0-9]+$' || { echo 'ERROR: unsupported installed version' >&2; return 1; }
    old_tag=$(printf '%s' "${old%-*}" | sed 's/~rc/-rc./')
    prior="${name}_${old_tag}-${old##*-}_${arch}"
    arch=${arch%.ipk}
}
check_forward() (
    prior=$(awk 'NR==1{split($2,f,"_");print f[2]}' target.sha256)
    printf '%s\n' "$prior" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?-[0-9]+$' || exit 1
    opkg compare-versions "$(opkg_version "$prior")" '<' "${VER}-1" || exit 1
    awk -F'  ' '{split($2,f,"_");print f[1],substr($2,length(f[1])+length(f[2])+3)}' target.sha256 > "$TMPDIR/old.set" || exit 1
    awk -F'  ' '{split($2,f,"_");print f[1],substr($2,length(f[1])+length(f[2])+3)}' "$TMPDIR/selected.sha256" > "$TMPDIR/new.set" || exit 1
    cmp -s "$TMPDIR/old.set" "$TMPDIR/new.set" || exit 1
)
recovery_meta() {
  case "$file" in
      homenet_*.ipk|homenet-access_*.ipk) arch="$ARCH" ;;
      homenet-web_*.ipk|luci-app-homenet_*.ipk) arch=all ;;
      *) exit 1 ;;
    esac
    name=${file%%_*}
    asset=${file#*_}
    asset=${asset%%_*}
    printf '%s\n' "$asset" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?-[0-9]+$' || exit 1
    [ "$file" = "${name}_${asset}_${arch}.ipk" ] || exit 1
    old=$(opkg_version "$asset")
    check_memory || exit 1
    tar -xzOf "$file" ./control.tar.gz > "$TMPDIR/pinned-control.tgz" || exit 1
    tar -xzOf "$TMPDIR/pinned-control.tgz" ./control > "$TMPDIR/control" || exit 1
    for field in "Package: $name" "Version: $old" "Architecture: $arch"; do
      [ "$(grep "^${field%%:*}:" "$TMPDIR/control")" = "$field" ] || exit 1
    done
}
# Check the actual control fields, not just pinned filenames. Accept only
# dependency expressions used by the official IPKs. Never ask opkg to
# obtain a missing platform package in offline mode.
offline_control() {
  arch=${1#*_*_}
  for field in "Package: ${1%%_*}" "Version: $VER-1" "Architecture: ${arch%.ipk}"; do
    [ "$(grep "^${field%%:*}:" "$TMPDIR/control")" = "$field" ] || return 1
  done
  # Require the complete, single-line dependency field of each official UI.
  case "$1" in
    "$PKG_WEB") platform_deps='uhttpd, uhttpd-mod-ubus, rpcd' ;;
    "$PKG_LUCI") platform_deps='luci-base, rpcd' ;;
    *) platform_deps= ;;
  esac
  if [ -n "$platform_deps" ]; then
    [ "$(grep -iE '^Depends[[:blank:]]*:|^[[:blank:]]' "$TMPDIR/control")" = \
      "Depends: $platform_deps, homenet (>= $CORE_MIN)" ] || return 1
  fi
  sed -n 's/^Depends:[[:space:]]*//p' "$TMPDIR/control" | tr ',' '\n' > "$TMPDIR/deps"
  while read -r dep constraint; do
    case "$dep" in
      homenet) [ -n "$platform_deps" ] || return 1 ;;
      ''|-*|*[!a-zA-Z0-9+_.-]*) return 1 ;;
      *)
        if [ -n "$constraint" ] || ! opkg status "$dep" | grep -q '^Status: .* installed$'; then
          echo "ERROR: offline install requires a compatible preinstalled $dep" >&2
          return 1
        fi ;;
    esac
  done < "$TMPDIR/deps"
}
space_for_packages() {
  # Use the verified package metadata, never assume a fixed compression
  # ratio or credit files that may live on a read-only lower filesystem.
  required=2048
  for file do
    check_memory || return 1
    tar -xzOf "$TMPDIR/$file" ./control.tar.gz > "$TMPDIR/$file.ctl" || return 1
    tar -xzOf "$TMPDIR/$file.ctl" ./control > "$TMPDIR/control" || return 1
    if [ -n "$OFFLINE" ]; then
      offline_control "$file" || { echo "ERROR: offline metadata or dependency mismatch for $file" >&2; return 1; }
    fi
    bytes=$(awk '$1=="Installed-Size:"{print $2}' "$TMPDIR/control")
    case "$bytes" in ''|*[!0-9]*|?????????*) echo "ERROR: invalid Installed-Size for $file" >&2; return 1;; esac
    required=$((required + (bytes + 1023) / 1024))
  done
  resources "$required"
}
# Read exactly one member from tar -O, never buffering the executable.
# fullblock handles short pipe reads. Unlike head -c on BusyBox, dd never
# consumes bytes belonging to the next member.
read_member() {
  blocks=$(($1 / 8192))
  tail_bytes=$(($1 % 8192))
  if [ "$blocks" -gt 0 ]; then
    dd iflag=fullblock bs=8192 count="$blocks" 2>/dev/null || return 1
  fi
  if [ "$tail_bytes" -gt 0 ]; then
    dd iflag=fullblock bs="$tail_bytes" count=1 2>/dev/null || return 1
  fi
}

rpc_link=/usr/libexec/rpcd/homenet
luci_link=/www/luci-static/resources/homenet-web
opkg_info=/usr/lib/opkg/info
package_link() {
  case "${1%%_*}" in
    homenet) link=$rpc_link; target=/usr/bin/homenet ;;
    luci-app-homenet) link=$luci_link; target=/usr/share/homenet/www ;;
    *) link= target= ;;
  esac
}

# Read the ordered inventory separately from stdin. No package path is
# extracted to disk. Both modes share the path policy and per-file SHA256.
hash_members() {
  while read -r size member <&3; do
    case "$member" in
      */) continue ;;
      ".$rpc_link"|".$luci_link")
        # Exactly once in its owner's IPK. Compact tar lists names only.
        [ "$member" = ".$link" ] || return 1
        [ "$size" = link ] || [ "$size" = - ] || return 1
        link=
        continue ;;
      *'/../'*|*[!A-Za-z0-9_./-]*) return 1 ;;
      ./usr/*|./etc/*|./www/*|./lib/*) ;;
      *) return 1 ;;
    esac
    : > "$TMPDIR/read-ok"
    if [ "$size" = - ]; then
      digest=$(tar -xzOf "$source_ipk" ./data.tar.gz |
        (tar -xzO "$member" && echo ok > "$TMPDIR/read-ok") | sha256sum) || return 1
    else
      digest=$( (read_member "$size" && echo ok > "$TMPDIR/read-ok") | sha256sum) || return 1
    fi
    [ -s "$TMPDIR/read-ok" ] || return 1
    if [ "$member" = ./etc/config/homenet_web ]; then
      # Mutable setting. Pin only the default of a fresh target Web install.
      [ "$1" = "$PKG_WEB" ] && [ -n "$PROTECT$RESUME" ] || continue
      printf '%s\n' "${digest%% *}" > "$TMPDIR/web-default.sha256" || return 1
      continue
    fi
    printf '%s  %s\n' "${digest%% *}" "${member#.}" >> "$ipk.check" || return 1
  done
  [ -z "$link" ] && [ -s "$ipk.check" ] || return 1
  if [ "$#" = 2 ]; then
    # One trailing byte, emitted only after successful extraction. A short
    # final dd would consume this byte. Any extra data also fails the check.
    [ "$(wc -c)" -eq 1 ] || return 1
  fi
}

# Probe only a known local file. Some compact tar builds cannot print
# the ordered size and name fields even when dd supports full blocks.
stream_tar_supported() (
  cd "$TMPDIR" || exit 1
  printf x > stream-probe || exit 1
  tar -cf - ./stream-probe 2>/dev/null | LC_ALL=C tar -tvf - 2>/dev/null |
    awk 'NR==1 && /^-/ && NF==6 && $3=="1" && $6=="./stream-probe" {ok=1}
         END {exit !(NR==1 && ok)}'
)
payload_digests() {
  check_memory || return 1
  ipk="$TMPDIR/$1"
  source_ipk="${2:-$TMPDIR}/$1"
  : > "$ipk.check"
  package_link "$1"
  # Recheck each package. Leave another 1 MiB beyond the 24 MiB floor for
  # extra short-lived pipeline processes, otherwise use the original reader.
  if [ "$available" -ge 25600 ] && dd iflag=fullblock bs=1 count=0 </dev/null 2>/dev/null && stream_tar_supported; then
    # Verified IPK. Two passes irrespective of the file count.
    tar -xzOf "$source_ipk" ./data.tar.gz | LC_ALL=C tar -tzv > "$TMPDIR/member-list" || return 1
    awk -v link=".$link" -v target="$target" '
      /^d/ && NF==6 && $6 ~ /\/$/ {next}
      /^l/ && NF==8 && $7=="->" && $6==link && $8==target {print "link",$6;next}
      /^-/ && NF==6 && $3 ~ /^(0|[1-9][0-9]*)$/ && length($3)<=9 && $6 !~ /\/$/ && !seen[$6]++ {print $3,$6;next}
      {exit 1}' "$TMPDIR/member-list" > "$TMPDIR/members" || return 1
    : > "$ipk.outer"
    : > "$ipk.inner"
    (tar -xzOf "$source_ipk" ./data.tar.gz && echo ok > "$ipk.outer") |
      (tar -xzO && echo ok > "$ipk.inner" && printf x) | hash_members "$1" stream 3< "$TMPDIR/members" || return 1
    [ -s "$ipk.outer" ] && [ -s "$ipk.inner" ]
  else
    # Minimal BusyBox builds and low-memory devices retain the
    # individual-member path. A failed streaming check never falls back.
    tar -xzOf "$source_ipk" ./data.tar.gz | tar -tz > "$TMPDIR/member-list" || return 1
    sed 's/^/- /' "$TMPDIR/member-list" > "$TMPDIR/members" || return 1
    hash_members "$1" 3< "$TMPDIR/members"
  fi
}
# A correct target can still vanish on LuCI removal if both packages
# claim the RPC entry. Include installed components omitted by --no-luci.
check_link_owner() (
  owner=$opkg_info/${1%%_*}.list
  set --
  for pkg in homenet homenet-web luci-app-homenet homenet-access; do
    list=$opkg_info/$pkg.list
    if [ "$list" != "$owner" ] && [ ! -e "$list" ] && [ ! -L "$list" ]; then continue; fi
    [ -f "$list" ] && [ ! -L "$list" ] || exit 1
    set -- "$@" "$list"
  done
  awk -v owner="$owner" -v link="$link" '
    $0==link {count++; if (FILENAME==owner) own=1}
    END {exit !(count==1 && own)}' "$@"
)
check_payload() {
  package_link "$1"
  if [ -n "$link" ]; then
    check_link_owner "$1" || return 1
    [ -L "$link" ] && [ "$(readlink "$link")" = "$target" ] || return 1
  fi
  sha256sum -c "$TMPDIR/$1.check" >/dev/null 2>&1
}
check_hooks() (
  name=$1
  control=$2
  tar -tzf "$control" > "$TMPDIR/hooks.tmp" || exit 1
  for hook in preinst postinst prerm postrm; do
    installed="$opkg_info/$name.$hook"
    count=$(grep -Fxc "./$hook" "$TMPDIR/hooks.tmp" || :)
    if [ "$count" = 1 ]; then
      [ -f "$installed" ] && [ ! -L "$installed" ] || exit 1
      tar -xzOf "$control" "./$hook" > "$TMPDIR/hook.tmp" || exit 1
      cmp -s "$TMPDIR/hook.tmp" "$installed" || exit 1
    elif [ "$count" != 0 ] || [ -e "$installed" ] || [ -L "$installed" ]; then exit 1; fi
  done
)
check_target() {
  check_payload "$1" && check_hooks "${1%%_*}" "$TMPDIR/$1.ctl"
}
preflight_versions() {
  for file do
    name=${file%%_*}
    meta=$(opkg status "$name" 2>/dev/null) || {
      echo "ERROR: cannot read installed package state for $name. No packages changed." >&2; return 1
    }
    # Only an empty result means absent. A truncated status record must
    # never bypass the same-version file check or the downgrade check.
    old=$(printf '%s\n' "$meta" | awk '
      NF {present=1}
      /^Version:/ {n++; if ($0=="Version: " $2) v=$2}
      END {if (present && (n!=1 || v !~ /^[a-zA-Z0-9.+_~-]+$/)) exit 1; print v}') || {
      echo "ERROR: ambiguous installed version for $name. No packages changed." >&2; return 1
    }
    if [ "$name" = homenet-access ] && printf '%s\n' "$meta" | grep -Eq '^Depends:.*wireguard-tools'; then
      echo 'ERROR: previous access package uses a different interface. Review it separately. No packages changed.' >&2; return 1
    fi
    if [ -n "$old" ] && [ "$old" != "${VER}-1" ]; then
      opkg compare-versions "$old" '<' "${VER}-1" 2>/dev/null || {
        rc=$?
        echo "ERROR: $name version comparison failed ($old -> ${VER}-1, opkg rc=$rc). No packages changed." >&2
        return 1
      }
      # Never transfer a link between packages during an in-place upgrade.
      package_link "$file"
      if [ -n "$link" ] && ! check_link_owner "$file"; then
        echo "ERROR: cannot verify $name ownership of $link. No packages changed." >&2
        return 1
      fi
    fi
    payload_digests "$file" || { echo "ERROR: invalid package contents for $name" >&2; return 1; }
    if [ "$old" = "${VER}-1" ] && ! check_target "$file"; then
      echo "ERROR: $name $old has different installed files. Use a newer package revision. No packages changed." >&2
      return 1
    fi
  done
}
# A local recovery set is opt-in. Trust only an independently pinned
# manifest, then match package metadata, installed payload and lifecycle hooks.
check_previous() (
  # Keep transient metadata off the backup volume. Isolate it from the
  # target payload checks, even if both sets use identical filenames.
  mkdir -p "$TMPDIR/old" && cd "$TMPDIR/old" || exit 1
  TMPDIR=$PWD
  control=${2:-control.tmp}
  if [ "$#" = 1 ]; then
    check_memory || exit 1
    tar -xzOf "$recovery/$prior" ./control.tar.gz > "$control" || exit 1
    tar -xzOf "$control" ./control > fields.tmp || exit 1
    for field in "Package: $name" "Version: $old" "Architecture: $1"; do
      [ "$(grep "^${field%%:*}:" fields.tmp)" = "$field" ] || exit 1
    done
  fi
  check_hooks "$name" "$control" || exit 1
  payload_digests "$prior" "$recovery" && check_payload "$prior" || exit 1
)
