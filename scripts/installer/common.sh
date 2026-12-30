#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Safe OpenWrt installer/upgrader for HomeNet packages.
# - Auto-resolves the latest published release tag by default (or accepts --version)
# - Detects router architecture from the active package database
# - Downloads release packages + sha256sums and verifies every checksum before install
# - Never passes --force-* flags to the package manager
# Usage:
#   sh install-openwrt.sh [--version latest|v1.0.0-rc.8] [--proxy URL | --offline DIR SHA256] [--no-luci] [--with-access] [--protect DIR [--previous DIR SHA256] [--prepare-only]] [--resume DIR SHA256 [--forward SHA256]] [--dry-run]
#   sh install-openwrt.sh --backup-only DIR [--previous DIR SHA256]
#   sh install-openwrt.sh --check-rollback DIR SHA256
set -eu

R=
keys_dir=
REPO="nbsean/HomeNet"
TAG="latest"
PROXY=""
WITH_LUCI=1
WITH_ACCESS=0
DRY_RUN=0
PROTECT=""
RESUME=""
PIN=""
FORWARD=""
PREVIOUS=""
PREVIOUS_SUM=""
BACKUP_ONLY=0
CHECK_ROLLBACK=0
PREPARE_ONLY=0
OFFLINE=""
OFFLINE_SUM=""
VERSION_SET=0
recovery="not requested"

usage() {
  cat <<'EOF'
Usage: sh install-openwrt.sh [--version latest|vX.Y.Z] [--proxy URL | --offline DIR SHA256] [--no-luci] [--with-access] [--protect DIR [--previous DIR SHA256] [--prepare-only]] [--resume DIR SHA256 [--forward SHA256]] [--dry-run]
       sh install-openwrt.sh --backup-only DIR [--previous DIR SHA256]
       sh install-openwrt.sh --check-rollback DIR SHA256
       sh install-openwrt.sh --check-only [--check-network]

Options:
  --keys-dir DIR  Override embedded APK key for isolated offline testing only
  --version TAG   Release tag to install (default: latest)
  --proxy URL     Use proxy for GitHub requests (e.g. openclash or http://127.0.0.1:7893)
                  If omitted and direct GitHub fails, auto-retries via local OpenClash
  --no-luci       Skip luci-app-homenet
  --with-access   Also install optional homenet-access for Tailscale (auto-upgrade if already installed)
  --backup-only DIR  Back up installed components and settings without selecting a target
  --check-rollback DIR SHA256  Offline comparison with a pinned backup or recovery set. No restore
  --offline DIR SHA256  Stage local packages from a pinned manifest (explicit --version, dependencies installed)
  --protect DIR   Keep verified old packages and private config under DIR before upgrade
  --previous DIR SHA256  Use local old packages for --protect or --backup-only (required for offline backup)
  --prepare-only  Stop after protected preflight and backup, before the first package change
  --resume DIR SHA256  Resume the same protected upgrade using its original printed digest
  --forward SHA256  With --resume only, pin a strictly newer release manifest for repair
  --check-only    Report installed core/RPC, runtime and LAN Web without changing packages
  --check-network With --check-only, also test YouTube DNS and HTTPS via the active policy once
  --dry-run       Print resolved tag, architecture, URLs, and the package manager command only
  -h, --help      Show this help message

Use absolute directories. Verify SHA256 of the complete sha256sums independently.
Keep private backups and the printed digests separately. Use a standalone backup
as --previous, never as --resume. Offline mode still checks local RPC and LAN Web.
EOF
}

# Same criterion for an idempotent resume, the final gate and local checks.
#@BACKENDS@
installed_version() {
  package_status=$(pkg_status "$1") || return 1
  parse_installed
}

# Standalone diagnostics never enter tag resolution or the installer. Never
# echo RPC payloads, endpoint addresses, node names or transport errors.
read_status() {
  ubus call homenet status '{}' >"$TMPDIR/status" 2>/dev/null || return 1
  ok=$(jsonfilter -e '@.homenet_version' <"$TMPDIR/status" 2>/dev/null) || return 1
  [ -n "$ok" ]
}
check_web() {
  port="$(uci -q get homenet_web.main.port 2>/dev/null || :)"
  case "$port" in ''|*[!0-9]*|??????*) port=8090 ;; esac
  if [ "$port" -lt 1024 ] || [ "$port" -gt 65535 ]; then port=8090; fi
  web_result=disabled
  if [ "$(uci -q get homenet_web.main.enabled 2>/dev/null || :)" != 0 ];then
    addr=$(ubus call network.interface.lan status | jsonfilter -e '@["ipv4-address"][0].address') || return 1
    case "$addr" in ''|*[!0-9.]*) return 1;; esac
    curl -q -fs --noproxy '*' --max-time 4 -o "$TMPDIR/web.check" "http://$addr:$port/" || return 1
    cmp -s "$TMPDIR/web.check" /usr/share/homenet/www/index.html || return 1
    web_result=verified
  fi
}
read_runtime() {
  runtime=$(jsonfilter -e '@.runtime.state' <"$TMPDIR/status" 2>/dev/null || :)
  loaded=$(jsonfilter -e '@.config.loaded_state' <"$TMPDIR/status" 2>/dev/null || :)
  case "$runtime" in running|failed|stopped) ;; *) runtime=unknown ;; esac
  case "$loaded" in loaded|not_loaded) ;; *) loaded=unknown ;; esac
}
media_running() {
  instance_running /etc/init.d/homenet-media instance1
}
# Some rc.common versions pass a literal wildcard to procd's instance lookup.
instance_running() {
  [ -x "$1" ] && { "$1" running "$2" || "$1" running; } >/dev/null 2>&1
}
# A protected resume must retain the obligations captured before the package manager ran,
# even if its first attempt interrupted the services. No Internet requests.
# Older removal hooks may stop and disable the console during an upgrade.
# Keep startup and runtime independent and respect the operator's switch.
web_init=/etc/init.d/homenet-web
restore_web() {
  [ "$need_web" != 00 ] || return 0
  [ -x "$web_init" ] && [ ! -L "$web_init" ] || return 1
  case "$need_web" in
    1?) "$web_init" enabled >/dev/null 2>&1 || "$web_init" enable || return 1 ;;
  esac
  case "$need_web" in
    ?1)
      [ "$(uci -q get homenet_web.main.enabled)" = 1 ] || return 0
      instance_running "$web_init" homenet-web || "$web_init" start || return 1 ;;
  esac
}
capture_runtime() {
  if [ ! -s "$TMPDIR/required.web" ] && [ -x "$web_init" ] && [ ! -L "$web_init" ] &&
     installed_version homenet-web >/dev/null; then
    enabled=0; running=0
    if "$web_init" enabled >/dev/null 2>&1; then enabled=1; fi
    if instance_running "$web_init" homenet-web; then running=1; fi
    need_web=$enabled$running
  fi
  if installed_version homenet >/dev/null; then
    if read_status; then
      read_runtime
      [ "$runtime" != running ] || need_core=1
      [ "$loaded" != loaded ] || [ "$runtime" = stopped ] || need_config=1
    else
      echo 'WARNING: prior runtime unavailable. Only confirmed services can be compared.' >&2
    fi
    if media_running; then need_media=1; fi
  fi
}
report_local() {
  read_runtime
  echo "Core: $runtime. Loaded configuration: $loaded. LAN Web: $web_result."
}
review() {
  ubus call homenet network_review "$1" >"$TMPDIR/review" 2>/dev/null &&
    [ "$(jsonfilter -e '@.ok' <"$TMPDIR/review" 2>/dev/null)" = true ] &&
    [ "$(jsonfilter -e "$2" <"$TMPDIR/review" 2>/dev/null)" = "$3" ]
}
check_only() {
  result=0
  version=$(installed_version homenet) || version=
  read_status || { echo 'RPC status unavailable. Network checks skipped.' >&2; return 1; }
  if [ "$version" = "$ok" ]; then echo 'Installed core and RPC version match.'
  else echo 'Installed core and RPC version mismatch.'; result=1; fi
  check_web || { web_result=failed; result=1; }
  report_local
  if [ "$runtime/$loaded" != running/loaded ]; then
    echo 'Active configuration not confirmed. Network checks skipped.'
    return 1
  fi
  if [ "$1" = --check-network ]; then
    proof=
    if review '{"query":"www.youtube.com"}' '@.state' applied; then
      proof=$(jsonfilter -e '@.dns_proof' <"$TMPDIR/review" 2>/dev/null) || proof=
    fi
    case "$proof" in *[!0-9a-f]*) proof= ;; esac
    if [ "${#proof}" = 64 ] && review "{\"query\":\"www.youtube.com\",\"dns_probe\":true,\"dns_proof\":\"$proof\"}" '@.dns.result' resolved; then
      echo 'DNS: resolved.'
    else echo 'DNS: not confirmed.'; result=1; fi
    if review '{"query":"service:youtube"}' '@.http' 204; then
      echo 'HTTPS via active policy: HTTP 204.'
    else echo 'HTTPS via active policy: not confirmed.'; result=1; fi
  else echo 'DNS and HTTPS: not requested.'; fi
  return "$result"
}

if [ "${1:-}" = --check-only ]; then
  [ "$#" = 1 ] || { [ "$#" = 2 ] && [ "$2" = --check-network ]; } || exit 2
  TMPDIR="$(mktemp -d "${TMPDIR:-/tmp}/homenet-check.XXXXXX")"
  trap 'rm -rf "$TMPDIR"' EXIT
  select_backend
  check_only "${2:-}"
  exit $?
fi

if [ "${1:-}" = --check-rollback ]; then
  [ "$#" = 3 ] || { [ "$#" = 5 ] && [ "$4" = --keys-dir ]; } || exit 2
  [ -n "$2" ] || exit 2
  CHECK_ROLLBACK=1
  RESUME="$2"; PIN="$3"
  shift 3
fi

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || { echo "ERROR: --version requires a tag (e.g. latest or v1.0.0-rc.8)" >&2; exit 2; }
      TAG="$2"
      VERSION_SET=1
      shift 2
      ;;
    --proxy)
      [ "$#" -ge 2 ] || { echo "ERROR: --proxy requires a URL or 'openclash' (e.g. http://127.0.0.1:7893)" >&2; exit 2; }
      case "$2" in
        openclash|http://*|https://*|socks5://*|socks5h://*) PROXY="$2" ;;
        *) echo "ERROR: invalid --proxy value (expected openclash, http://, https://, socks5://, or socks5h://)" >&2; exit 2 ;;
      esac
      shift 2
      ;;
    --previous)
      [ "$#" -ge 3 ] && [ -n "$2" ] && [ -z "$PREVIOUS" ] || exit 2
      PREVIOUS="$2"; PREVIOUS_SUM="$3"; shift 3 ;;
    --forward)
      [ "$#" -ge 2 ] && [ -z "$FORWARD" ] && [ -n "$2" ] || exit 2
      FORWARD="$2"; shift 2 ;;
    --resume)
      [ "$#" -ge 3 ] && [ -n "$2" ] && [ -z "$RESUME" ] || exit 2
      RESUME="$2"; PIN="$3"; shift 3 ;;
    --offline)
      [ "$#" -ge 3 ] && [ -n "$2" ] && [ -z "$OFFLINE" ] || exit 2
      OFFLINE="$2"; OFFLINE_SUM="$3"; shift 3 ;;
    --prepare-only)
      PREPARE_ONLY=1; shift ;;
    --protect|--backup-only)
      [ "$#" -ge 2 ] && [ -n "$2" ] && [ -z "$PROTECT" ] || exit 2
      if [ "$1" = --backup-only ]; then BACKUP_ONLY=1; fi
      PROTECT="$2"; shift 2 ;;
    --with-access)
      WITH_ACCESS=1
      shift
      ;;
    --no-luci)
      WITH_LUCI=0
      shift
      ;;
    --keys-dir)
      [ "$#" -ge 2 ] && [ -z "$keys_dir" ] || exit 2
      case "$2" in /*) keys_dir=$2 ;; *) exit 2;; esac
      shift 2;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [ -n "$FORWARD" ]; then
  case "$FORWARD" in *[!0-9a-f]*) exit 2;; esac
  [ -n "$RESUME" ] && [ "${#FORWARD}" = 64 ] || exit 2
fi
if [ -n "$RESUME" ]; then
  [ -z "$PROTECT$PREVIOUS" ] && { [ "$TAG" != latest ] || [ "$CHECK_ROLLBACK" = 1 ]; } || {
    echo 'ERROR: resume needs an explicit version and cannot replace a backup' >&2; exit 2
  }
  case "$RESUME" in /*) ;; *) exit 2;; esac
  case "$PIN" in *[!0-9a-f]*) exit 2;; esac
  [ "${#PIN}" -eq 64 ] || exit 2
fi
local_source() {
  case "$1" in /*) ;; *) return 1;; esac
  case "$2" in *[!0-9a-f]*) return 1;; esac
  [ "${#2}" -eq 64 ] && [ -d "$1" ] && [ ! -L "${1%/}" ]
}
if [ "$BACKUP_ONLY" = 1 ] && { [ "$VERSION_SET" = 1 ] || [ "$WITH_LUCI" = 0 ] ||
     [ "$WITH_ACCESS" = 1 ] || [ "$PREPARE_ONLY" = 1 ] || [ -n "$OFFLINE" ]; }; then
  echo 'ERROR: --backup-only selects installed components automatically. Omit target and package options.' >&2; exit 2
fi
if [ "$PREPARE_ONLY" = 1 ] && [ -z "$PROTECT" ]; then
  echo 'ERROR: --prepare-only requires --protect' >&2; exit 2
fi
if [ -n "$PREVIOUS" ]; then
  [ -n "$PROTECT" ] && local_source "$PREVIOUS" "$PREVIOUS_SUM" || exit 2
fi
if [ -n "$OFFLINE" ]; then
  [ -z "$PROXY" ] && [ "$TAG" != latest ] && local_source "$OFFLINE" "$OFFLINE_SUM" || {
    echo 'ERROR: --offline needs an absolute directory, manifest digest and explicit --version without --proxy' >&2; exit 2
  }
  if [ -n "$PROTECT" ] && [ -z "$PREVIOUS" ]; then
    echo 'ERROR: offline --protect also requires --previous DIR SHA256' >&2; exit 2
  fi
fi
if [ -n "$keys_dir" ] && [ -z "$OFFLINE" ] && [ "$CHECK_ROLLBACK" = 0 ] &&
   { [ "$BACKUP_ONLY" = 0 ] || [ -z "$PREVIOUS" ]; }; then
  echo 'ERROR: --keys-dir cannot override the APK key for downloads' >&2; exit 2
fi
TMPDIR="$(mktemp -d "${TMPDIR:-/tmp}/homenet-install.XXXXXX")"
chmod 700 "$TMPDIR"
CURL_CFG=""
gate_owned=0
cleanup() {
  if [ "$gate_owned" = 1 ]; then rmdir "$run_dir/upgrade.guard" || :; fi
  rm -rf "$TMPDIR"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP

has_env_proxy() {
  [ -n "${https_proxy:-}${HTTPS_PROXY:-}${all_proxy:-}${ALL_PROXY:-}" ]
}

valid_port() {
  case "$1" in
    ''|*[!0-9]*) return 1 ;;
  esac
  [ "$1" -ge 1024 ] && [ "$1" -le 65535 ]
}

curl_escape() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'
}

write_proxy_cfg() {
  url="$1"
  user="${2:-}"
  pass="${3:-}"
  for value in "$url" "$user" "$pass"; do
    if [ "$value" != "$(printf '%s' "$value" | LC_ALL=C tr -d '\000-\037\177')" ]; then
      echo "ERROR: invalid control character in proxy settings" >&2
      return 1
    fi
  done
  CURL_CFG="${TMPDIR}/curl.cfg"
  (
    umask 077
    printf 'proxy = "%s"\n' "$(curl_escape "$url")" > "$CURL_CFG"
    if [ -n "$user" ] && [ -n "$pass" ]; then
      printf 'proxy-user = "%s:%s"\n' "$(curl_escape "$user")" "$(curl_escape "$pass")" >> "$CURL_CFG"
    fi
  )
}

setup_openclash_proxy() {
  command -v uci >/dev/null 2>&1 || return 1
  [ "$(uci -q get openclash.config.enable || true)" = "1" ] || return 1
  oc_url=""
  p="$(uci -q get openclash.config.mixed_port || true)"
  if valid_port "$p"; then
    oc_url="http://127.0.0.1:${p}"
  else
    p="$(uci -q get openclash.config.http_port || true)"
    if valid_port "$p"; then
      oc_url="http://127.0.0.1:${p}"
    else
      p="$(uci -q get openclash.config.socks_port || true)"
      if valid_port "$p"; then
        oc_url="socks5h://127.0.0.1:${p}"
      fi
    fi
  fi
  [ -n "$oc_url" ] || return 1
  oc_user=""
  oc_pass=""
  i=0
  while uci -q get "openclash.@authentication[${i}]" >/dev/null 2>&1; do
    if [ "$(uci -q get "openclash.@authentication[${i}].enabled" || true)" = "1" ]; then
      u="$(uci -q get "openclash.@authentication[${i}].username" || true)"
      pw="$(uci -q get "openclash.@authentication[${i}].password" || true)"
      if [ -n "$u" ] && [ -n "$pw" ]; then
        oc_user="$u"
        oc_pass="$pw"
        break
      fi
    fi
    i=$((i + 1))
  done
  PROXY="$oc_url"
  write_proxy_cfg "$oc_url" "$oc_user" "$oc_pass" || return 1
  return 0
}

if [ "$PROXY" = "openclash" ]; then
  if ! setup_openclash_proxy; then
    echo "ERROR: local OpenClash proxy is not enabled or has no valid port in UCI" >&2
    exit 1
  fi
elif [ -n "$PROXY" ]; then
  write_proxy_cfg "$PROXY"
fi

proxy_hint() {
  echo "Hint: if GitHub is unreachable directly from this router, retry with:" >&2
  echo "  sh install-openwrt.sh --proxy openclash                # local OpenClash (with UCI auth if set)" >&2
  echo "  sh install-openwrt.sh --proxy http://<LAN-proxy>:<port>" >&2
}

curl_github() {
  asset=$1
  shift
  set -- "$@" -o "$asset"
  if [ -n "$CURL_CFG" ]; then
    curl -K "$CURL_CFG" --retry 2 --connect-timeout 15 "$@"
    return $?
  fi
  if has_env_proxy; then
    curl --retry 2 --connect-timeout 15 "$@"
    return $?
  fi
  # The retry budget bounds when another attempt starts, not download time.
  # All callers use -o. Only the asset caller supplies a regular output file.
  if curl --retry 1 --retry-max-time 8 --connect-timeout 8 "$@"; then
    return 0
  else
    direct_rc=$?
  fi
  # A partially received asset is evidence the direct route worked. Retry
  # it once from byte zero before switching. Never resume across routes.
  retried=0
  case "$direct_rc" in
    18|28|56|92)
      if [ -f "$asset" ] && [ -s "$asset" ]; then
        retried=1
        echo "Direct download interrupted; retrying the file once from the start ..." >&2
        if curl --connect-timeout 8 "$@"; then
          return 0
        else
          direct_rc=$?
        fi
      fi
      ;;
  esac
  if setup_openclash_proxy; then
    echo "Direct GitHub connection failed; retrying via local OpenClash proxy (${PROXY}) ..." >&2
    curl -K "$CURL_CFG" --retry 2 --connect-timeout 15 "$@"
    return $?
  fi
  if [ "$retried" = 0 ] && [ "$direct_rc" = 28 ]; then
    curl --connect-timeout 8 "$@"
    return $?
  fi
  return "$direct_rc"
}

resolve_latest_tag() {
  if ! command -v curl >/dev/null 2>&1; then
    echo "ERROR: curl is required to resolve the latest release tag (or pass --version vX.Y.Z)" >&2
    exit 1
  fi
  hdr_file="$(mktemp "${TMPDIR:-/tmp}/homenet-hdr.XXXXXX")"
  if ! curl_github /dev/null -fsSI -D "$hdr_file" "https://github.com/${REPO}/releases/latest"; then
    rm -f "$hdr_file"
    echo "ERROR: failed to resolve latest release tag from GitHub redirect" >&2
    proxy_hint
    exit 1
  fi
  loc="$(tr -d '\r' < "$hdr_file" | awk 'tolower($1) == "location:" { print $2; exit }')"
  rm -f "$hdr_file"
  resolved="${loc##*/}"
  if [ -z "$resolved" ] || [ "$resolved" = "latest" ]; then
    echo "ERROR: failed to resolve latest release tag from GitHub redirect" >&2
    proxy_hint
    exit 1
  fi
  TAG="$resolved"
}

if [ "$BACKUP_ONLY$CHECK_ROLLBACK" = 00 ]; then
  if [ "$TAG" = latest ]; then
    resolve_latest_tag
    case "$TAG" in *-*) echo 'ERROR: latest must be stable' >&2; exit 2 ;; esac
  fi
  if ! printf "%s" "$TAG" | grep -Eq "^v(0|[1-9][0-9]*)([.](0|[1-9][0-9]*)){2}(-rc[.][1-9][0-9]*)?$" || [ "$(printf "%s" "$TAG" | wc -l)" -ne 0 ]; then
    echo "ERROR: expected vX.Y.Z or vX.Y.Z-rc.N" >&2; exit 2
  fi
fi
ASSET_VERSION=${TAG#v}
select_backend
ARCH="$(detect_arch)"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
set_package_names
echo "Detected architecture : ${ARCH}"
if [ "$CHECK_ROLLBACK" = 1 ]; then
  echo 'Read-only rollback review. No download, restore or downgrade.'
elif [ "$BACKUP_ONLY" = 1 ]; then
  if [ "$DRY_RUN" = 1 ]; then echo '[dry-run] Would back up installed components and private configuration only.'; exit 0; fi
else
  if access_installed; then
    WITH_ACCESS=1
  else
    state=$?
    [ "$state" = 1 ] || { echo 'ERROR: optional component status inconsistent' >&2; exit 1; }
  fi
  set -- "$PKG_CORE" "$PKG_WEB"
  if [ "$WITH_LUCI" -eq 1 ]; then set -- "$@" "$PKG_LUCI"; fi
  if [ "$WITH_ACCESS" -eq 1 ]; then set -- "$@" "$PKG_ACCESS"; fi
  echo "Release tag           : ${TAG}"
  echo "Packages              : $*"
fi
if [ "$DRY_RUN" -eq 1 ]; then
  if [ -n "$OFFLINE" ]; then echo '[dry-run] Would verify local assets:'
  else echo "[dry-run] Would download from ${BASE_URL}:"; fi
  echo "  - sha256sums"
  echo "  - homenet-$TAG-openwrt-$bundle_format-$ARCH.tar (or legacy packages)"
  if [ "$PM" = apk ]; then echo "  - homenet-$TAG-audit.tar (or legacy payloads.tsv)"; fi
  printf '  - %s\n' "$@"
  if [ "$PREPARE_ONLY" = 1 ]; then echo '[dry-run] Would preflight and back up only.'; exit 0; fi
  printf '[dry-run] Would verify SHA-256 and run:\n  %s' "$install_label"
  printf ' ./%s' "$@"
  printf '\n'
  exit 0
fi

if [ "$CHECK_ROLLBACK" = 0 ] && { [ "$BACKUP_ONLY" = 0 ] || [ -z "$PREVIOUS" ]; } && ! command -v curl >/dev/null 2>&1; then
  echo "ERROR: curl is required for asset downloads or LAN Web verification" >&2
  exit 1
fi
if ! command -v sha256sum >/dev/null 2>&1; then
  echo "ERROR: sha256sum is required to verify release assets" >&2
  exit 1
fi
if [ "$PM" = apk ]; then
  prepare_apk_keys || { echo 'ERROR: APK trust setup failed. No packages changed.' >&2; exit 1; }
fi

copy_local() {
  if [ ! -f "$1" ] || [ -L "$1" ]; then echo "ERROR: missing or unsafe local ${1##*/}" >&2; return 1; fi
  # Never install from a mutable source. Reserve memory before copying
  # into the private work area or a recovery directory on tmpfs.
  bytes=$(wc -c < "$1") || return 1
  resources 2048 "$bytes" || return 1
  cp "$1" "$2"
}
select_checksum() {
  # One canonical line for the literal filename. Never evaluate user-supplied paths.
  awk -v f="$1" 'length($1)==64 && $1 ~ /^[0-9a-f]+$/ && $0==$1 "  " f { print; n++ } END { exit n!=1 }' "$2" || {
    echo "ERROR: missing or duplicate checksum for $1" >&2; return 1
  }
}
stage_asset() {
  if [ -n "$OFFLINE" ]; then
    copy_local "$OFFLINE/$1" "$TMPDIR/$1"
    return
  fi
  echo "Downloading $1 ..."
  if ! curl_github "${TMPDIR}/$1" -fsSL "${BASE_URL}/$1"; then
    echo "ERROR: failed to download $1 from ${BASE_URL}/$1" >&2
    proxy_hint
    exit 1
  fi
}

# The normal path never removes packages, bypasses dependency checks or
# downgrades. Protected upgrades additionally keep a private recovery set.
check_memory() {
  available=$(awk '$1=="MemAvailable:"{print $2; exit}' /proc/meminfo)
  case "$available" in ''|*[!0-9]*) echo 'ERROR: memory status unavailable' >&2; return 1;; esac
  [ "$available" -ge 24576 ] || { echo 'ERROR: less than 24 MiB available memory' >&2; return 1; }
}
resources() {
  check_memory || return 1
  if [ "$#" -gt 1 ]; then
    case "$2" in ''|*[!0-9]*|??????????*) return 1;; esac
    [ "$available" -ge $((24576 + ($2 + 1023) / 1024)) ] || { echo 'ERROR: insufficient memory to stage local file' >&2; return 1; }
  fi
  mount=/
  [ ! -d /overlay ] || mount=/overlay
  free=$(df -k "$mount" | awk 'END {print $(NF-2)}')
  case "$free" in ''|*[!0-9]*) echo 'ERROR: flash status unavailable' >&2; return 1;; esac
  [ "$free" -ge "$1" ] || { echo "ERROR: need $1 KiB writable, $free KiB available" >&2; return 1; }
}
