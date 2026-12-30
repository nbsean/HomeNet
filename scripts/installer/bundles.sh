# shellcheck shell=sh
# SPDX-License-Identifier: GPL-3.0-or-later
bundled() {
  grep -q '  homenet-v.*-openwrt-.*[.]tar$' "$1"
}

# Called in a subshell. Both the names and the file types must match before
# extraction. Reject warnings too (some tar implementations strip leading /).
fetch_archive() {
  archive=$1
  shift
  outer=$(select_checksum "$archive" "$manifest") || return 1
  dest=$(mktemp -d "$TMPDIR/bundle.XXXXXX") || return 1
  tar_path="$dest/$archive"
  if [ -n "$source_dir" ]; then
    copy_local "$source_dir/$archive" "$tar_path" || return 1
  else
    curl_github "$tar_path" -fsSL "https://github.com/$REPO/releases/download/v$ASSET_VERSION/$archive" || return 1
  fi
  digest=$(sha256sum "$tar_path") || return 1
  [ "${digest%% *}" = "${outer%% *}" ] || { echo 'ERROR: archive digest mismatch' >&2; return 1; }
  LC_ALL=C tar -tf "$tar_path" >"$dest/names" 2>"$dest/warnings" || return 1
  [ ! -s "$dest/warnings" ] || return 1
  LC_ALL=C tar -tvf "$tar_path" >"$dest/types" 2>"$dest/warnings" || return 1
  [ ! -s "$dest/warnings" ] || return 1
  awk -v n="$#" 'substr($0,1,1)!="-" || / -> | link to / {bad=1} END{exit bad || NR!=n}' "$dest/types" || return 1
  printf '%s\n' "$@" | LC_ALL=C sort >"$dest/expected" || return 1
  LC_ALL=C sort "$dest/names" >"$dest/actual" || return 1
  cmp -s "$dest/expected" "$dest/actual" || { echo 'ERROR: unsafe archive members' >&2; return 1; }
}

stage_inventory() (
  ASSET_VERSION=$1 manifest=$2 source_dir=$3
  fetch_archive "homenet-v$1-audit.tar" LICENSE THIRD_PARTY_NOTICES.md payloads.tsv release-proof.json || exit 1
  (cd "$dest" && tar -xf "$tar_path" payloads.tsv) || exit 1
  [ -f "$dest/payloads.tsv" ] && [ ! -L "$dest/payloads.tsv" ] || exit 1
  mv "$dest/payloads.tsv" "$4/" && rm -rf "$dest"
)

stage_bundle() (
  ASSET_VERSION=$1 manifest=$2 source_dir=$3 target=$4 selection=$5
  shift 5
  set_package_names || exit 1
  fetch_archive "homenet-v$ASSET_VERSION-openwrt-$bundle_format-$ARCH.tar" \
    "$PKG_CORE" "$PKG_WEB" "$PKG_LUCI" "$PKG_ACCESS" sha256sums || exit 1
  bytes=$(wc -c < "$tar_path") || exit 1
  resources 2048 "$bytes" || exit 1
  (cd "$dest" && tar -xf "$tar_path" sha256sums "$@") || exit 1
  [ -f "$dest/sha256sums" ] && [ ! -L "$dest/sha256sums" ] || exit 1
  awk 'END{exit NR!=4}' "$dest/sha256sums" || exit 1
  for pkg in "$PKG_CORE" "$PKG_WEB" "$PKG_LUCI" "$PKG_ACCESS"; do
    select_checksum "$pkg" "$dest/sha256sums" >/dev/null || exit 1
  done
  for pkg do
    [ -f "$dest/$pkg" ] && [ ! -L "$dest/$pkg" ] || exit 1
    select_checksum "$pkg" "$dest/sha256sums" >> "$dest/selected" || exit 1
  done
  (cd "$dest" && sha256sum -c selected) || exit 1
  rm -f "$tar_path" || exit 1
  for pkg do mv "$dest/$pkg" "$target/" || exit 1; done
  cat "$dest/selected" >> "$selection" && rm -rf "$dest"
)
