# shellcheck shell=sh
# SPDX-License-Identifier: GPL-3.0-or-later
# All target operations use only local files. System feeds and keys stay intact.
prepare_apk_keys() {
  if [ -n "$keys_dir" ]; then
    [ -d "$keys_dir" ] && [ ! -L "${keys_dir%/}" ] || return 1
    echo 'WARNING: offline test APK keys selected. Official signer not enforced.' >&2
    return 0
  fi
  keys_dir="$TMPDIR/keys.d"
  mkdir "$keys_dir" || return 1
  cat >"$keys_dir/homenet.pub" <<'HOMENET_APK_KEY' || return 1
#@APK_PUBLIC_KEY@
HOMENET_APK_KEY
  key_digest=$(sha256sum "$keys_dir/homenet.pub") || return 1
  [ "${key_digest%% *}" = '#@APK_KEY_SHA256@' ]
}
apk_local() {
  apk --no-network --repositories-file /dev/null --keys-dir "$keys_dir" "$@"
}
detect_arch() {
  machine=$(apk --print-arch) || return 1
  case "$machine" in
    x86_64|aarch64_cortex-a53|aarch64_generic) echo "$machine" ;;
    *) echo 'ERROR: unsupported package ABI' >&2; return 1 ;;
  esac
}
pkg_name() {
  case "$1" in
    homenet-access-[0-9]*) echo homenet-access ;;
    homenet-web-[0-9]*) echo homenet-web ;;
    luci-app-homenet-[0-9]*) echo luci-app-homenet ;;
    homenet-[0-9]*) echo homenet ;;
    *) return 1 ;;
  esac
}
pkg_arch() {
  case "$1" in
    homenet|homenet-access) echo "$ARCH" ;;
    *) echo noarch ;;
  esac
}
set_package_names() {
  bundle_format=apk
  VER=$(printf '%s' "$ASSET_VERSION" | sed 's/-rc[.]/_rc/')
  native_version=$VER-r1
  PKG_CORE="homenet-$native_version-$ARCH.apk"
  PKG_WEB="homenet-web-$native_version-noarch.apk"
  PKG_LUCI="luci-app-homenet-$native_version-noarch.apk"
  PKG_ACCESS="homenet-access-$native_version-$ARCH.apk"
  install_label='apk add'
}
# Querying a missing package succeeds with []. An abnormal script state
# still includes "installed", so require exactly one status and one record.
pkg_status() (
  apk --no-network --repositories-file /dev/null query --installed --format json --fields name,version,arch,status "$1" >"$TMPDIR/db.json" 2>/dev/null || exit 1
  if [ "$(tr -d ' \t\r\n' <"$TMPDIR/db.json")" = '[]' ]; then exit 0; fi
  [ "$(jsonfilter -i "$TMPDIR/db.json" -e '@[*].name')" = "$1" ] || exit 1
  [ "$(jsonfilter -i "$TMPDIR/db.json" -e '@[*].status[*]')" = installed ] || exit 1
  if [ "$1" != tailscale ]; then
    ARCH=$(detect_arch) || exit 1
    [ "$(jsonfilter -i "$TMPDIR/db.json" -e '@[*].arch')" = "$(pkg_arch "$1")" ] || exit 1
  fi
  jsonfilter -i "$TMPDIR/db.json" -e '@[0].version'
)
parse_installed() { [ -n "$package_status" ] && printf '%s\n' "$package_status"; }
access_installed() (
  state=$(pkg_status homenet-access) || exit 2
  [ -n "$state" ]
)
access_old() { return 1; }
tailscale_ready() { installed_version tailscale >/dev/null; }
web_version_matches() { [ "$(installed_version homenet-web)" = "$native_version" ]; }
valid_native() { printf '%s\n' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(_rc[1-9][0-9]*)?-r[0-9]+$'; }
prior_name() {
  valid_native "$old" || return 1
  old_tag=$(printf '%s' "${old%-r*}" | sed 's/_rc/-rc./')
  arch=$(pkg_arch "$name")
  prior="$name-$old-$arch.apk"
}
target_inventory() (
  if bundled "$TMPDIR/sha256sums"; then
    stage_inventory "$ASSET_VERSION" "$TMPDIR/sha256sums" "$OFFLINE" "$TMPDIR"
    exit $?
  fi
  stage_asset payloads.tsv || exit 1
  select_checksum payloads.tsv "$TMPDIR/sha256sums" >"$TMPDIR/rows.sum" || exit 1
  cd "$TMPDIR" && sha256sum -c rows.sum >/dev/null
)
prior_inventory() (
  # Keep the recovery inventory pinned along with the original packages.
  if bundled "$sums"; then
    if [ ! -e "$recovery/payloads.tsv" ]; then
      stage_inventory "$old_tag" "$sums" "$PREVIOUS" "$recovery" || exit 1
      (cd "$recovery" && sha256sum payloads.tsv >>sha256sums) || exit 1
      echo "$old_tag" > "$TMPDIR/inventory.version"
    fi
    [ "$(cat "$TMPDIR/inventory.version")" = "$old_tag" ]
    exit $?
  fi
  item=$(select_checksum payloads.tsv "$sums") || exit 1
  if [ ! -e "$recovery/payloads.tsv" ]; then
    if [ -n "$PREVIOUS" ]; then copy_local "$PREVIOUS/payloads.tsv" "$recovery/payloads.tsv" || exit 1
    else curl_github "$recovery/payloads.tsv" -fsSL "$url/payloads.tsv" || exit 1; fi
    echo "$item" >> "$recovery/sha256sums" || exit 1
  fi
  cd "$recovery" && printf '%s\n' "$item" | sha256sum -c - >/dev/null
)
# Verify before parsing. Never take a public key from the download directory.
inspect_apk() (
  [ -d "$keys_dir" ] && [ ! -L "$keys_dir" ] || exit 1
  [ -f "$1" ] && [ ! -L "$1" ] || exit 1
  apk_local verify "$1" >/dev/null 2>&1 || exit 1
  apk_local adbdump --format json "$1" >"$TMPDIR/control.json" || exit 1
  field() { jsonfilter -i "$TMPDIR/control.json" -e "$1"; }
  [ "$(field '@.info.name')" = "$2" ] && [ "$(field '@.info.version')" = "$3" ] &&
    [ "$(field '@.info.arch')" = "$4" ] || exit 1
  field '@.info["installed-size"]'
)
space_for_packages() {
  required=2048
  for file do
    check_memory || return 1
    name=$(pkg_name "$file") || return 1
    bytes=$(inspect_apk "$TMPDIR/$file" "$name" "$native_version" "$(pkg_arch "$name")") ||
      { echo 'ERROR: package signature or metadata not verified. No packages changed.' >&2; return 1; }
    case "$bytes" in ''|0|*[!0-9]*|?????????*) return 1 ;; esac
    required=$((required + (bytes+1023)/1024))
  done
  resources "$required"
}
inventory() {
  awk -F '\t' -v key="$1" '$1==key {
    if(NF!=5 || length($4)!=4 || $4!~/^0[0-7]+$/ || seen[$3]++) exit 1
    if($2=="hook"){if($3!~/^(pre|post)-(install|upgrade|deinstall)$/)exit 1}
    else if(($2!="file" && $2!="link") || $3!~/^\/[A-Za-z0-9._+\/-]+$/ || index($3,"..")) exit 1
    if(length($5)!=64 || $5!~/^[0-9a-f]+$/)exit 1
    print $2,$3,$4,$5; n++
  } END{if(!n)exit 1}' "$2/payloads.tsv" > "$TMPDIR/list.$1"
}
# BusyBox stat is not shipped by every target. Check numeric uid/gid and
# mode using the same ls -n interface required by the recovery guard.
check_mode() {
  LC_ALL=C ls -ldn "$1" | awk -v mode="$2" '
    NR==1 && $3==0 && $4==0 && $1~/^-[rwxtsS-]+$/ {
      s="0"; for(i=2;i<=8;i+=3){
        n=(substr($1,i,1)=="r")*4+(substr($1,i+1,1)=="w")*2+(substr($1,i+2,1)=="x")
        s=s n
      }
      ok=(s==mode && $1!~/[sSt]/)
    } END{exit !ok}'
}
link_matches() (
  [ -L "$1" ] || exit 1
  readlink -n "$1" >"$TMPDIR/link.tmp" || exit 1
  actual=$(sha256sum "$TMPDIR/link.tmp") || exit 1
  [ "${actual%% *}" = "$2" ]
)
verify_payload() (
  base=$1; version=$2; dir=$3
  pkg=$(pkg_name "$base") || exit 1
  inventory "$base" "$dir" || exit 1
  tar -tzf /lib/apk/db/scripts.tar.gz > "$TMPDIR/script-list" || exit 1
  count=0
  while read -r kind path mode expected; do
    case "$kind" in
      link)
        link_matches "$path" "$expected" || exit 1
        grep -Fqx "$path" "/lib/apk/packages/$pkg.list" || exit 1
        continue ;;
      file)
        [ -f "$path" ] && [ ! -L "$path" ] || exit 1
        if [ "$path" = /etc/config/homenet_web ]; then continue; fi
        check_mode "$path" "$mode" || exit 1
        actual=$(sha256sum "$path") || exit 1 ;;
      hook)
        member=$(awk -v start="$pkg-$version.X1" -v end=".$path" 'index($0,start)==1 && substr($0,length($0)-length(end)+1)==end{print;n++}END{exit n!=1}' "$TMPDIR/script-list") || exit 1
        tar -xzOf /lib/apk/db/scripts.tar.gz "$member" > "$TMPDIR/hook.tmp" || exit 1
        actual=$(sha256sum "$TMPDIR/hook.tmp") || exit 1
        count=$((count+1)) ;;
      *) exit 1 ;;
    esac
    [ "${actual%% *}" = "$expected" ] || exit 1
  done <"$TMPDIR/list.$base"
  awk -v p="$pkg-$version.X1" -v n="$count" 'index($0,p)==1 {c++}END{exit c+0!=n}' "$TMPDIR/script-list"
)
check_target() { verify_payload "$1" "$native_version" "$TMPDIR"; }
check_previous() (
  inspect_apk "$recovery/$prior" "$name" "$old" "$arch" >/dev/null || exit 1
  verify_payload "$prior" "$old" "$recovery"
)
preflight_versions() (
  for file do
    name=$(pkg_name "$file") || exit 1
    old=$(pkg_status "$name") || { echo "ERROR: inconsistent package state for $name" >&2; exit 1; }
    if [ -n "$old" ]; then
      valid_native "$old" || exit 1
      if [ "$old" = "$native_version" ]; then check_target "$file" || exit 1
      else [ "$(apk version -t "$old" "$native_version")" = '<' ] || exit 1; fi
    fi
    inventory "$file" "$TMPDIR" || exit 1
    if [ "$name" = homenet-web ]; then
      awk '$1=="file"&&$2=="/etc/config/homenet_web"{print $4;n++}END{exit n!=1}' "$TMPDIR/list.$file" > "$TMPDIR/web-default.sha256" || exit 1
    fi
    while read -r kind path mode expected;do
      [ "$kind" = link ] || continue
      if [ -e "$path" ] || [ -L "$path" ]; then
        [ -n "$old" ] && link_matches "$path" "$expected" &&
          grep -Fqx "$path" "/lib/apk/packages/$name.list" || exit 1
      fi
    done < "$TMPDIR/list.$file"
  done
)
apply_local() (
  how=$1;shift
  for f do set -- "$@" "./$f"; shift; done
  if [ "$how" = preflight ]; then apk_local add --simulate "$@"
  else apk_local add "$@"; fi
)
simulate() { apply_local preflight "$@"; }
commit_packages() { apply_local install "$@"; }
parse_asset() {
  name=$(pkg_name "$file") || return 1
  arch=$(pkg_arch "$name")
  old=${file#"$name"-}
  old=${old%"-$arch.apk"}
  valid_native "$old" && [ "$name-$old-$arch.apk" = "$file" ]
}
recovery_meta() {
  parse_asset || return 1
  check_memory && inspect_apk "./$file" "$name" "$old" "$arch" >/dev/null || return 1
  : > "$TMPDIR/control"
}
check_forward() (
  for list in target.sha256 "$TMPDIR/selected.sha256"; do
    : > "$TMPDIR/now.set"
    while read -r digest file; do
      parse_asset || exit 1
      if [ "$list" = target.sha256 ]; then
        [ "$(apk version -t "$old" "$native_version")" = '<' ] || exit 1
      else [ "$old" = "$native_version" ] || exit 1; fi
      echo "$name $arch" >> "$TMPDIR/now.set"
    done <"$list"
    if [ "$list" = target.sha256 ]; then cp "$TMPDIR/now.set" "$TMPDIR/old.set" || exit 1; fi
  done
  cmp -s "$TMPDIR/now.set" "$TMPDIR/old.set"
)
