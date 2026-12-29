#!/usr/bin/env bash
# CI helper for the OpenWrt rootfs workflows (PR-G4, blueprint part 2 C4-c):
# fetch a version-pinned OpenWrt 23.05.6 or 24.10.8 x86_64 rootfs and run a
# signature-checked `opkg update` against a mirror with official fallback.
#
#   rootfs.sh fetch <dir>        rootfs into <dir> (official -> mirror)
#   rootfs.sh opkg-update <dir>  feeds: mirror first, official fallback
#
# Trust rules (never relaxed):
# - tarballs must match the
#   pinned sha256 below. A hash/digest mismatch fails at once: no retry, no
#   fallback to another source.
# - /etc/openwrt_release must say 23.05.6 or 24.10.8 / x86/64 / x86_64.
# - opkg keeps `option check_signature`; Packages.sig is verified by opkg with
#   the usign keys shipped inside the rootfs (/etc/opkg/keys). Any
#   "Signature check failed" fails at once (opkg itself still exits 0 then).
#   No key is ever taken from a mirror.
# - Only network errors, timeouts and HTTP 5xx are retried.
set -euo pipefail

OPENWRT_VERSION=${OPENWRT_VERSION:-24.10.8}
case "$OPENWRT_VERSION" in
  23.05.6) ROOTFS_SHA256=79add2eb647ff03d838cc25cc9d0f923fb9aba1e6e738198034d02ca5a2a8622 ;;
  24.10.8) ROOTFS_SHA256=6c94190246a54088e3984fc0c4cbbb518972abb2b10a28e30a0c41554eea8b9d ;;
  *) echo 'Unsupported rootfs' >&2;exit 1 ;;
esac
ROOTFS_PATH="releases/${OPENWRT_VERSION}/targets/x86/64/openwrt-${OPENWRT_VERSION}-x86-64-rootfs.tar.gz"
OFFICIAL=https://downloads.openwrt.org
MIRROR=https://mirrors.cicku.me/openwrt

summary() {
  echo "$*"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "- $*" >> "$GITHUB_STEP_SUMMARY"; fi
}
die() { echo "FATAL: $*" >&2; summary "FATAL: $*"; exit 1; }
now() { date +%s; }

# ---- rootfs -----------------------------------------------------------------

curl_fetch() {
  local url="$1" out="$2" code rc=0
  code=$(curl -sS -L --connect-timeout 20 --max-time 180 --speed-limit 51200 --speed-time 30 \
    -o "$out" -w '%{http_code}' "$url") || rc=$?
  echo "curl $url rc=$rc http=$code"
  if [ "$rc" -eq 0 ] && [ "$code" = "200" ]; then return 0; fi
  case "$code" in 5??|000) return 1 ;; esac
  [ "$rc" -ne 0 ] && [ "$code" = "200" ] && return 1
  return 2
}

from_tarball() {
  local dir="$1" base="$2" label="$3" i rc t0 sum
  local tgz=/tmp/openwrt-rootfs.tar.gz
  for i in 1 2 3; do
    t0=$(now); rc=0
    curl_fetch "$base/$ROOTFS_PATH" "$tgz" || rc=$?
    [ "$rc" -eq 0 ] && break
    echo "$label rootfs attempt $i/3 failed ($(( $(now) - t0 )) s)"
    [ "$rc" -eq 2 ] && return 1
    [ "$i" -lt 3 ] && sleep 10
  done
  [ "$rc" -eq 0 ] || return 1
  sum=$(sha256sum "$tgz" | awk '{print $1}')
  [ "$sum" = "$ROOTFS_SHA256" ] || die "$label rootfs sha256 $sum != pinned $ROOTFS_SHA256 (no retry)"
  summary "rootfs source: $label $base (download ${i}/3 ok in $(( $(now) - t0 )) s, sha256 $sum)"
  sudo mkdir -p "$dir"
  sudo tar -xzf "$tgz" -C "$dir" || die "cannot unpack the $label rootfs tarball"
}

check_release() {
  local f="$1/etc/openwrt_release"
  [ -f "$f" ] || die "missing /etc/openwrt_release"
  cat "$f"
  grep -qx "DISTRIB_RELEASE='${OPENWRT_VERSION}'" "$f" || die "rootfs is not OpenWrt ${OPENWRT_VERSION}"
  grep -qx "DISTRIB_TARGET='x86/64'" "$f" || die "rootfs target is not x86/64"
  grep -qx "DISTRIB_ARCH='x86_64'" "$f" || die "rootfs arch is not x86_64"
  summary "openwrt_release: $(grep -E '^DISTRIB_(RELEASE|REVISION|TARGET|ARCH)=' "$f" | tr '\n' ' ')"
}

fetch() {
  local dir="$1"
  [ ! -e "$dir" ] || die "$dir already exists"
  if ! from_tarball "$dir" "$OFFICIAL" official; then
    from_tarball "$dir" "$MIRROR" mirror || die "no rootfs source available"
  fi
  check_release "$dir"
  # The archive has no devtmpfs. TLS in the 24.10 client requires /dev/random
  # even when urandom exists. Supply only the two read-only entropy devices.
  [ -d "$dir/dev" ] && [ ! -L "$dir/dev" ] || die "invalid rootfs dev directory"
  sudo mknod -m 444 "$dir/dev/random" c 1 8
  sudo mknod -m 444 "$dir/dev/urandom" c 1 9
}

# ---- opkg feeds ---------------------------------------------------------------

check_signature_on() {
  grep -qx 'option check_signature' "$1/etc/opkg.conf" || die "opkg.conf lost 'option check_signature'"
  ls "$1/etc/opkg/keys/" | grep -q . || die "no usign keys in /etc/opkg/keys"
}

set_feeds() {
  local dir="$1" base="$2"
  sudo sed -i -E "s#^(src/gz [^ ]+ )https?://[^ ]+/(releases/${OPENWRT_VERSION}/)#\1${base}/\2#" \
    "$dir/etc/opkg/distfeeds.conf"
  cat "$dir/etc/opkg/distfeeds.conf"
  [ "$(grep -c "^src/gz [^ ]* ${base}/releases/${OPENWRT_VERSION}/" "$dir/etc/opkg/distfeeds.conf")" -eq \
    "$(grep -c '^src/gz ' "$dir/etc/opkg/distfeeds.conf")" ] || die "feed rewrite to $base incomplete"
}

# try_update <dir> <label>: 0 ok, 1 retryable; signature failure is fatal.
try_update() {
  local dir="$1" label="$2" log=/tmp/opkg-update.log rc=0 feeds passed t0
  t0=$(now)
  sudo timeout 300 chroot "$dir" /bin/sh -c 'opkg update' > "$log" 2>&1 || rc=$?
  cat "$log"
  if grep -q 'Signature check failed' "$log"; then
    die "opkg Packages.sig verification failed on $label feeds (no retry)"
  fi
  feeds=$(grep -c '^src/gz ' "$dir/etc/opkg/distfeeds.conf")
  passed=$(grep -c '^Signature check passed' "$log" || true)
  if [ "$rc" -eq 0 ] && [ "$passed" -eq "$feeds" ]; then
    summary "opkg feeds: $label, update in $(( $(now) - t0 )) s, Signature check passed ${passed}/${feeds}"
    return 0
  fi
  echo "opkg update on $label: rc=$rc, signatures passed ${passed}/${feeds} ($(( $(now) - t0 )) s)"
  # Retry/fallback only for download failures (uclient-fetch "wget returned"
  # = network/HTTP error) or the timeout; anything else is fatal.
  if [ "$rc" -eq 124 ] || grep -Eq 'Failed to download .*wget returned [0-9]+' "$log"; then
    return 1
  fi
  die "opkg update on $label failed for a non-download reason (no retry)"
}

opkg_update() {
  local dir="$1" i
  check_signature_on "$dir"
  set_feeds "$dir" "$MIRROR"
  for i in 1 2; do
    try_update "$dir" mirror && { check_signature_on "$dir"; return 0; }
    [ "$i" -lt 2 ] && sleep 15
  done
  echo "mirror feeds unavailable, falling back to the official feeds"
  set_feeds "$dir" "$OFFICIAL"
  for i in 1 2 3; do
    try_update "$dir" official && { check_signature_on "$dir"; return 0; }
    [ "$i" -lt 3 ] && sleep 15
  done
  die "opkg update failed on mirror and official feeds"
}

case "${1:-}" in
  fetch) [ $# -eq 2 ] || die "usage: $0 fetch <dir>"; fetch "$2" ;;
  opkg-update) [ $# -eq 2 ] || die "usage: $0 opkg-update <dir>"; opkg_update "$2" ;;
  *) die "usage: $0 fetch|opkg-update <dir>" ;;
esac
