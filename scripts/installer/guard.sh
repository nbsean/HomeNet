# shellcheck shell=sh
# Only snapshot HomeNet settings, never the system VPN or its keys. An omitted
# entry (including an absent config.sha256) pins the absence of that file.
CONFIG_FILES='etc/config/homenet_web etc/homenet/intent.json etc/homenet/secrets.yaml'
cfg_dir=/etc/homenet
oc_dir=/etc/openclash
pending_dir=/var/run/homenet-v4
run_dir=/var/run/homenet
tx_dir=/root/openclash_backups

# Publish the gate first. New tasks check it after acquiring their flock.
# On older systems use the kernel's lock table if flock is unavailable.
idle_file() (
  [ ! -L "$1" ] || exit 1
  [ -e "$1" ] || exit 0
  [ -f "$1" ] || exit 1
  if command -v flock >/dev/null 2>&1; then
    exec 8<"$1"
    flock -n 8
  else
    inode=$(ls -di "$1" | awk '{print $1}')
    [ -n "$inode" ] && awk -v i="$inode" '$2=="FLOCK" && $6 ~ (":" i "$") {exit 1}' /proc/locks
  fi
)
transactions_idle() {
  idle_file "$run_dir/task.lock" && idle_file "$tx_dir/.homenet.lock" || return 1
  for item in "$tx_dir/pending" "$tx_dir/tx-state.json"; do
    [ ! -e "$item" ] && [ ! -L "$item" ] || return 1
  done
}

upgrade_gate() {
  [ ! -L "$run_dir" ] || return 1
  if [ ! -d "$run_dir" ]; then mkdir -m 700 "$run_dir" || return 1; fi
  mkdir -m 700 "$run_dir/upgrade.guard" || return 1
  gate_owned=1
  transactions_idle
}
review_idle() {
  if [ -L "$run_dir" ] || [ -e "$run_dir/upgrade.guard" ] || [ -L "$run_dir/upgrade.guard" ] || ! transactions_idle; then
    echo 'ERROR: upgrade, task or transaction busy. Finish recovery before review.' >&2
    return 1
  fi
}

# An inactive installation needs no login. An already managed exit must
# retain its identity, forwarding plan and boot ownership across a resume.
# Persist only the opaque revision, never VPN preferences or login state.
access_state() {
  [ ! -e "$cfg_dir/ts-exit-pending" ] && [ ! -L "$cfg_dir/ts-exit-pending" ] || return 1
  if [ ! -e "$cfg_dir/ts-exit-boot" ] && [ ! -L "$cfg_dir/ts-exit-boot" ]; then echo inactive; return; fi
  [ "$WITH_ACCESS" = 1 ] && [ -f "$cfg_dir/ts-exit-boot" ] && [ ! -L "$cfg_dir/ts-exit-boot" ] || return 1
  printf '%s\n' '{"action":"status"}' | /usr/bin/homenet-access manage >"$TMPDIR/access-status" 2>/dev/null || return 1
  [ "$(jsonfilter -i "$TMPDIR/access-status" -e '@.guard')" = armed ] &&
    [ "$(jsonfilter -i "$TMPDIR/access-status" -e '@.advertised')" = true ] &&
    [ "$(jsonfilter -i "$TMPDIR/access-status" -e '@.state')" = running ] &&
    [ -z "$(jsonfilter -i "$TMPDIR/access-status" -e '@.reason')" ] &&
    [ -z "$(jsonfilter -i "$TMPDIR/access-status" -e '@.protection')" ] || return 1
  rev=$(jsonfilter -i "$TMPDIR/access-status" -e '@.revision') || return 1
  [ "${#rev}" = 64 ] || return 1
  case "$rev" in *[!a-f0-9]*) return 1 ;; esac
  echo "$rev"
}
check_access() {
  if [ "$WITH_ACCESS" = 1 ]; then
    command -v tailscale >/dev/null 2>&1 && tailscale_ready || return 1
  fi
  actual_exit=$(access_state) && [ "$actual_exit" = "$need_exit" ]
}

# Keep the kernel lock local to the snapshot/check, never across network
# transfers, the package manager or service restarts. Match intent.Lock and PairPending.
# Older OpenWrt builds may have flock(2) but no flock utility. Also fence
# reads like intent.ReadFence: refuse pending transactions or a replaced
# vault/lock even if the content hashes subsequently returned to normal.
cfg_mark() {
  [ ! -L "$cfg_dir" ] || return 1
  if [ ! -e "$cfg_dir" ]; then echo absent; return; fi
  [ -d "$cfg_dir" ] || return 1
  for marker in .cfg-txn .cfg-stage .cfg-done; do
    if [ -e "$cfg_dir/$marker" ] || [ -L "$cfg_dir/$marker" ]; then
      echo 'ERROR: unfinished configuration transaction. Complete recovery before retrying.' >&2
      return 1
    fi
  done
  set -- "$cfg_dir"
  for entry in "$cfg_dir/.cfg.lock" "$cfg_dir/secrets.yaml" "$cfg_dir/intent.json"; do
    [ ! -L "$entry" ] || return 1
    [ -e "$entry" ] || continue
    [ -f "$entry" ] || return 1
    set -- "$@" "$entry"
  done
  ls -di "$@"
}
# Fast, read-only discriminator independent of the currently installed core.
# jsonfilter alone collapses duplicate keys and can coerce a string to 5.
# Consume JSON tokens to validate the root key and number spelling. Generated
# root keys are ASCII literals. Reject ambiguous escaped keys at this boundary.
schema5_file() (
  bytes=$(wc -c < "$1") || exit 1
  [ "$bytes" -gt 0 ] && [ "$bytes" -le 49152 ] || exit 1
  [ "$(LC_ALL=C tr -d '\000' < "$1" | wc -c)" -eq "$bytes" ] || exit 1
  LC_ALL=C awk '
    function fail() { bad=1; exit 1 }
    function nexttok(    ch) {
      sub(/^[ \t\r\n]+/,"",s)
      if (!length(s)) return ""
      ch=substr(s,1,1)
      if (ch=="\"") {
        if (!match(s,/^"([^"\\[:cntrl:]]|\\(["\\\/bfnrt]|u[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]))*"/)) fail()
      } else if (!match(s,/^([{}:,]|true|false|null|-?(0|[1-9][0-9]*)(\.[0-9]+)?([Ee][-+]?[0-9]+)?)/)) {
        if (ch!="[" && ch!="]") fail()
        RLENGTH=1
      }
      ch=substr(s,1,RLENGTH)
      s=substr(s,RLENGTH+1)
      return ch
    }
    function value(depth,t,    closebr,key) {
      if (depth>128) fail()
      if (t!="{" && t!="[") {
        if (t=="" || t=="}" || t=="]" || t=="," || t==":") fail()
        return
      }
      closebr=(t=="{" ? "}" : "]")
      t=nexttok()
      if (t==closebr) return
      while (1) {
        if (closebr=="}") {
          key=t
          if (substr(key,1,1)!="\"" || nexttok()!=":") fail()
          t=nexttok()
          if (!depth) {
            if (index(key,"\\") || seen[key]++) fail()
            if (tolower(key)=="\"schema_version\"") {
              if (key!="\"schema_version\"" || t!~/^5$/ || found++) fail()
            }
          }
        }
        value(depth+1,t)
        t=nexttok()
        if (t==closebr) return
        if (t!=",") fail()
        t=nexttok()
      }
    }
    { s=s $0 "\n" }
    END {
      t=nexttok()
      if (t!="{") fail()
      value(0,t)
      if (bad || found!=1 || nexttok()!="") fail()
    }
  ' "$1" >/dev/null 2>&1
)
# A missing intent alone does not prove this is a fresh installation.
# The same HomeNet paths may still belong to a live or interrupted setup.
runtime_clear() (
  staging=$oc_dir/sec_providers/.staging
  for dir in "$oc_dir" "$oc_dir/config" "$oc_dir/sec_providers" "$staging" \
      "$staging/v4" "$pending_dir" "$staging/v4/generations" "$pending_dir/generations"; do
    [ ! -L "$dir" ] || exit 1
    [ ! -e "$dir" ] || [ -d "$dir" ] || exit 1
  done
  for path in "$oc_dir/config/HomeNet-v4.yaml" "$oc_dir/HomeNet-v4.yaml" "$tx_dir/adopt-active"; do
    [ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
  done
  for dir in "$staging/v4" "$pending_dir"; do
    for path in "$dir/applied.json" "$dir/active.json"; do
      [ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
    done
    if [ -d "$dir/generations" ]; then
      entries=$(ls -Ai "$dir/generations") && [ -z "$entries" ] || exit 1
    fi
  done
)
schema_gate() (
  live=$cfg_dir/intent.json
  if [ ! -e "$live" ] && [ ! -L "$live" ]; then
    runtime_clear || {
      echo 'ERROR: missing intent.json with existing or unsafe HomeNet runtime paths. Verify ownership and back up the original installation separately before retrying.' >&2
      exit 1
    }
    exit 0
  fi
  if [ -L "$live" ] || [ ! -f "$live" ] || ! schema5_file "$live"; then
    echo 'ERROR: configuration mismatch. Expected schema 5. No packages changed.' >&2
    exit 1
  fi
  case "$VER" in
    1.*) ;;
    *) echo 'ERROR: existing schema 5 settings require a HomeNet 1.x target.' >&2; exit 1 ;;
  esac
)
install_ready() {
  schema_gate && check_config ready
}
with_config() (
  [ -n "$PROTECT$RESUME" ] || [ "$1" = schema_gate ] || [ "$1" = install_ready ] || exit 0
  before=$(cfg_mark) || exit 1
  lock="$cfg_dir/.cfg.lock"
  if [ -f "$lock" ]; then
    if command -v flock >/dev/null 2>&1; then
      exec 9<"$lock"
      flock -n 9 || { echo 'ERROR: configuration busy. Retry after saving.' >&2; exit 1; }
    elif [ -r /proc/locks ]; then
      # A paused writer may not have reached its journal yet.
      inode=$(ls -di "$lock" | awk '{print $1}')
      [ -n "$inode" ] && awk -v i="$inode" '$2=="FLOCK" && $6 ~ (":" i "$") {exit 1}' /proc/locks ||
        { echo 'ERROR: configuration busy. Retry after saving.' >&2; exit 1; }
    fi
  fi
  "$@" || exit 1
  after=$(cfg_mark) && [ "$before" = "$after" ] || exit 1
)

# Compare archived bytes to the HomeNet whitelist without extracting
# over the router. A successful listing alone cannot prove a coherent tar.
verify_config_archive() (
  archive=$recovery/config.tgz
  manifest=$TMPDIR/original.sha256
  if [ ! -s "$manifest" ]; then
    [ ! -e "$archive" ] && [ ! -L "$archive" ] && [ ! -e "$recovery/config.sha256" ]
    exit $?
  fi
  [ -f "$archive" ] && [ ! -L "$archive" ] || exit 1
  tar -tzf "$archive" > "$TMPDIR/archive.files" || exit 1
  : > "$TMPDIR/config.files"
  while read -r expected f; do
    case " $CONFIG_FILES " in *" $f "*) ;; *) exit 1;; esac
    [ -n "$f" ] && [ "${#expected}" = 64 ] || exit 1
    printf '%s\n' "$f" >> "$TMPDIR/config.files" || exit 1
    : > "$TMPDIR/read-ok"
    actual=$( (tar -xzOf "$archive" "$f" && echo ok > "$TMPDIR/read-ok") | sha256sum) || exit 1
    [ -s "$TMPDIR/read-ok" ] && [ "${actual%% *}" = "$expected" ] || exit 1
  done < "$manifest"
  cmp -s "$TMPDIR/archive.files" "$TMPDIR/config.files"
)

check_config() (
  [ -n "$PROTECT$RESUME" ] || exit 0
  original=$TMPDIR/original.sha256
  stage=$1
  set --
  for f in $CONFIG_FILES; do
    [ ! -L "/$f" ] || exit 1
    [ -e "/$f" ] || continue
    [ -f "/$f" ] || exit 1
    if [ "$f" = etc/config/homenet_web ] && ! grep -q '  etc/config/homenet_web$' "$original"; then
      # Only the package manager may legitimately introduce a new file. Require the
      # target version and its exact packaged default, never just a phase.
      [ "$stage" != snapshot ] || exit 1
      [ -n "$RESUME" ] || [ "$stage" = installed ] || exit 1
      if grep -Fq "  $PKG_WEB" "$recovery/sha256sums"; then exit 1; fi
      web_version_matches || exit 1
      # Before downloading there is no verified target yet. Recheck below
      # after staging and before the package manager can write anything.
      if [ "$stage" != early ]; then
        hash=$(sha256sum "/$f") || exit 1
        grep -Fqx "${hash%% *}" "$TMPDIR/web-default.sha256" || exit 1
      fi
      continue
    fi
    set -- "$@" "$f"
  done
  if [ "$#" -eq 0 ]; then [ ! -s "$original" ]; exit $?; fi
  (cd / && sha256sum "$@") > "$TMPDIR/live.sha256" || exit 1
  cmp -s "$original" "$TMPDIR/live.sha256"
)
snapshot_config() (
  # The live intent may have changed during the package manager preflight. A standalone
  # backup has no upgrade target and must remain available for inspection.
  [ "$BACKUP_ONLY" = 1 ] || schema_gate || exit 1
  set --
  for f in $CONFIG_FILES; do
    [ ! -L "/$f" ] || exit 1
    if [ -e "/$f" ]; then [ -f "/$f" ] || exit 1; set -- "$@" "$f"; fi
  done
  : > "$TMPDIR/original.sha256"
  if [ "$#" -gt 0 ]; then
    (cd / && sha256sum "$@") >"$TMPDIR/original.sha256" || exit 1
    cp "$TMPDIR/original.sha256" "$recovery/config.sha256" || exit 1
    tar -czf "$recovery/config.tgz" -C / "$@" || exit 1
  fi
  verify_config_archive && check_config snapshot
)
