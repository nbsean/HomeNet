# shellcheck shell=sh
record_previous() {
  [ -n "$PROTECT" ] || return 0
  case "$PROTECT" in /*) ;; *) echo 'ERROR: recovery location must be absolute' >&2; return 1;; esac
  [ -d "$PROTECT" ] && [ ! -L "$PROTECT" ] || { echo 'ERROR: invalid recovery directory' >&2; return 1; }
  case "$(cd "$PROTECT" && pwd -P)" in
    /www|/www/*|/usr/share/homenet/www|/usr/share/homenet/www/*)
      echo 'ERROR: recovery directory must be outside web roots' >&2; return 1 ;;
  esac
  umask 077
  recovery=$(mktemp -d "$(cd "$PROTECT" && pwd -P)/homenet-recovery.XXXXXX")
  chmod 700 "$recovery"
  echo "Recovery directory: $recovery"
  if [ -n "$PREVIOUS" ]; then
    copy_local "$PREVIOUS/sha256sums" "$TMPDIR/local.sha256" || return 1
    digest=$(sha256sum "$TMPDIR/local.sha256") || return 1
    [ "${digest%% *}" = "$PREVIOUS_SUM" ] || { echo 'ERROR: local recovery manifest mismatch' >&2; return 1; }
  fi
  # Capture the installed set even when --no-luci excludes an upgrade.
  # Only a successful empty query proves absence.
  for name in homenet homenet-web luci-app-homenet homenet-access; do
    if ! package_status=$(pkg_status "$name"); then
      echo "ERROR: cannot read installed package state for $name" >&2; return 1
    fi
    if [ -z "$package_status" ] && [ "$name" != homenet ]; then continue; fi
    old=$(parse_installed) || { echo "ERROR: $name installed state unconfirmed." >&2; return 1; }
    prior_name || return 1
    echo "$name $old $arch $old_tag $prior" >> "$TMPDIR/installed.rows" || return 1
  done
  while read -r name old arch old_tag prior; do
    url="https://github.com/${REPO}/releases/download/v$old_tag"
    sums="$TMPDIR/v${old%-*}.sha256"
    if [ -n "$PREVIOUS" ]; then
      sums="$TMPDIR/local.sha256"
    elif [ ! -s "$sums" ]; then curl_github "$sums" -fsSL "$url/sha256sums" || return 1; fi
    prior_inventory || return 1
    if bundled "$sums"; then
      if [ ! -f "$recovery/$prior" ]; then
        set --
        while read -r _ _ _ version file; do
          if [ "$version" = "$old_tag" ]; then set -- "$@" "$file"; fi
        done < "$TMPDIR/installed.rows"
        stage_bundle "$old_tag" "$sums" "$PREVIOUS" "$recovery" "$recovery/sha256sums" "$@" || return 1
      fi
      line=$(select_checksum "$prior" "$recovery/sha256sums") || return 1
    else
      line=$(select_checksum "$prior" "$sums") || return 1
      printf '%s\n' "$line" >> "$recovery/sha256sums" || return 1
      if [ -n "$PREVIOUS" ]; then
        copy_local "$PREVIOUS/$prior" "$recovery/$prior" || return 1
      else
        curl_github "$recovery/$prior" -fsSL "$url/$prior" || return 1
      fi
    fi
    if [ -n "$PREVIOUS" ] || [ "$BACKUP_ONLY" = 1 ]; then
      # Check this package before inspecting it. The full set is checked below.
      digest=$(sha256sum "$recovery/$prior") || return 1
      [ "${digest%% *}" = "${line%% *}" ] || { echo "ERROR: corrupt recovery package $prior" >&2; return 1; }
      check_previous "$arch" || { echo "ERROR: recovery package does not match installed $name" >&2; return 1; }
    fi
  done < "$TMPDIR/installed.rows"
  rm -f "$TMPDIR/installed.rows" "$TMPDIR/inventory.version" || return 1
  [ -s "$recovery/sha256sums" ] || { echo 'ERROR: protected upgrade requires an existing installation' >&2; return 1; }
  (cd "$recovery" && sha256sum -c sha256sums) || return 1
  with_config snapshot_config || { echo 'ERROR: configuration snapshot not verified.' >&2; return 1; }
  if [ "$BACKUP_ONLY" = 1 ]; then
    cat >"$recovery/RECOVER.txt" <<'EOF'
Keep this directory private. Never send config.tgz to another person.
Standalone backup. No upgrade target was selected. Keep the original
Backup SHA256 separately for --previous DIR SHA256, not --resume.
EOF
  else
    cat >"$recovery/RECOVER.txt" <<'EOF'
Keep this directory private. Never send config.tgz to another person.
To continue, repeat the original --version and package options using
--resume DIR PIN instead of --protect, --previous and --prepare-only.
For an offline resume, also repeat --offline DIR SHA256. Use only the digest
saved independently at the first run. Never derive a new PIN after a failure.
Resume requires the original downloads and unchanged settings.
If the package manager reports the target version but files are damaged, do not force
reinstall. For a strictly newer trusted release only, use --version with
--forward SHA256 (independently verified digest of its complete sha256sums).
Keep the original recovery PIN and package options for this repair.
After an interruption, the phase file shows the last attempted step only.
If it is missing or incomplete, verify the recovery files before any repair.
A completed package check does not confirm external connectivity.
EOF
  fi
  cat >>"$recovery/RECOVER.txt" <<'EOF'
Use a trusted management channel. From this directory verify sha256sum -c sha256sums.
For a read-only assessment use --check-rollback DIR SHA256 with the saved digest.
Check installed versions with the package manager and compare with the verified
package names here. Check remaining storage and resolve any failed dependency first.
If the original packages are missing, install only their matching verified packages.
If a higher version is installed, stop and review the downgrade plan manually.
Compare config.sha256 from / before deciding whether settings need restoring.
Do not extract over live configuration or remove VPN interfaces automatically.
After recovery verify RPC, Web, routing, access isolation and original settings.
EOF
  (cd "$recovery" || exit 1
    set -- RECOVER.txt
    if [ -f config.tgz ]; then set -- "$@" config.tgz config.sha256; fi
    if [ "$BACKUP_ONLY" = 0 ]; then
      cp "$TMPDIR/selected.sha256" target.sha256 || exit 1
      printf 'Runtime before: %s%s%s\n' "$need_core" "$need_config" "$need_media" >> RECOVER.txt || exit 1
      printf 'Console before: %s\n' "$need_web" >> RECOVER.txt || exit 1
      printf 'Exit before: %s\n' "$need_exit" >> RECOVER.txt || exit 1
      set -- "$@" target.sha256
    fi
    sha256sum "$@" >>sha256sums &&
    sha256sum -c sha256sums >/dev/null) || return 1
  digest=$(sha256sum "$recovery/sha256sums") || return 1
  # Flush the complete recovery set before the first package write.
  sync || return 1
  if [ "$BACKUP_ONLY" = 1 ]; then echo "Backup SHA256: ${digest%% *}"
  else echo "Resume SHA256: ${digest%% *}"; fi
  echo 'Recovery set verified. Contains private configuration. Keep offline and do not share.'
}
# An independently saved digest anchors the files. Never execute, source
# or unpack recovery input into the live filesystem. Shared by both
# protected resume and the standalone read-only rollback assessment.
verify_previous() {
  [ -d "$recovery" ] && [ ! -L "$recovery" ] || exit 1
  cd "$recovery" || exit 1
  [ "$(pwd -P)" = "$RESUME" ] || exit 1
  case "$RESUME" in /www|/www/*|/usr/share/homenet/www|/usr/share/homenet/www/*) exit 1 ;; esac
  owner=$(id -u) || exit 1
  LC_ALL=C ls -ldn . | awk -v uid="$owner" 'NR==1 && $1=="drwx------" && $3==uid {ok=1} END{exit !ok}' || exit 1
  [ ! -d phase ] && [ ! -L phase ] || exit 1
  [ -f sha256sums ] && [ ! -L sha256sums ] || exit 1
  digest=$(sha256sum sha256sums) || exit 1
  [ "${digest%% *}" = "$PIN" ] || exit 1
  while read -r _ file; do
    case "$file" in ''|*/*|*[!a-zA-Z0-9_.~-]*) exit 1 ;; esac
    [ -f "$file" ] && [ ! -L "$file" ] || { echo 'ERROR: missing or unsafe recovery file.' >&2; exit 1; }
  done <sha256sums
  sha256sum -c sha256sums >/dev/null || exit 1
  : > "$TMPDIR/original.sha256"
  if grep -q '  config[.]sha256$' sha256sums; then
    grep -q '  config[.]tgz$' sha256sums || exit 1
    cp config.sha256 "$TMPDIR/original.sha256" || exit 1
  elif [ -e config.sha256 ] || [ -L config.sha256 ]; then exit 1
  fi
  verify_config_archive || { echo 'ERROR: inconsistent configuration archive.' >&2; exit 1; }
}
resume_previous() (
  verify_previous
  grep -q '  target[.]sha256$' sha256sums || exit 1
  grep -q '  RECOVER[.]txt$' sha256sums || exit 1
  if grep -q '^Exit before:' RECOVER.txt; then
    awk '/^Exit before:/ {if (++n>1 || NF!=3 || ($3!="inactive" && (length($3)!=64 || $3 !~ /^[0-9a-f]+$/))) exit 1; print $3}' RECOVER.txt >"$TMPDIR/required.exit" || exit 1
  fi
  if grep -q '^Console before:' RECOVER.txt; then
    awk '/^Console before:/ {if (++n>1 || $0 !~ /^Console before: [01][01]$/) exit 1; print $3}' RECOVER.txt >"$TMPDIR/required.web" || exit 1
    [ -s "$TMPDIR/required.web" ] || exit 1
  fi
  if grep -q '^Runtime before:' RECOVER.txt; then
    awk '/^Runtime before:/ {if (++n>1 || $0 !~ /^Runtime before: [01][01][01]$/) exit 1; print $3}' RECOVER.txt >"$TMPDIR/required.runtime" || exit 1
    [ -s "$TMPDIR/required.runtime" ] || exit 1
  fi
  if [ -z "$FORWARD" ]; then
    cmp -s target.sha256 "$TMPDIR/selected.sha256" || exit 1
  else
    # Same-version file drift remains a hard stop in preflight_versions.
    # Require a second trust anchor and exactly the original component set.
    check_forward || exit 1
  fi
  with_config check_config early
)
rollback_config() {
  # The installed parser checks duplicate keys and the exact JSON type.
  intent=$cfg_dir/intent.json
  if [ -e "$intent" ] || [ -L "$intent" ]; then
    case "$old_core" in
      1.*) ;;
      *) echo 'ERROR: rollback requires a schema 5 core for this configuration.' >&2; return 1 ;;
    esac
    if [ ! -f "$intent" ] || [ -L "$intent" ] ||
       ! schema5_file "$intent" || ! /usr/bin/homenet intent validate --file "$intent" >/dev/null 2>&1; then
      echo 'ERROR: cannot validate schema 5 configuration.' >&2
      return 1
    fi
  fi
  check_config snapshot || {
    echo 'ERROR: live configuration or credentials differ. Save later edits separately and review the matched originals.' >&2
    return 1
  }
}
check_rollback() (
  review_idle || exit 1
  verify_previous
  grep -q '  RECOVER[.]txt$' sha256sums || exit 1
  if [ -e "$cfg_dir/ts-exit-pending" ] || [ -L "$cfg_dir/ts-exit-pending" ]; then
    echo 'ERROR: complete the pending exit operation before rollback.' >&2
    exit 1
  fi
  old_core=
  mismatch=0
  release=
  seen=' '
  while read -r _ file; do
    case "$file" in
      RECOVER.txt|target.sha256|config.sha256|config.tgz|payloads.tsv) continue ;;
      *) recovery_meta || exit 1 ;;
    esac
    case "$seen" in *" $name "*) exit 1 ;; esac
    seen="$seen$name "
    if [ "$name" = homenet ]; then old_core=$old; fi
    if [ "$name" = homenet-access ]; then
      if grep -Eq '^Depends:.*wireguard-tools' "$TMPDIR/control"; then
        echo 'ERROR: recovery set contains the previous access interface. Do not replace a managed Tailscale exit.' >&2
        exit 1
      fi
      if ! tailscale_ready || ! command -v tailscale >/dev/null 2>&1; then
        echo 'ERROR: required Tailscale installation not confirmed.' >&2; exit 1
      fi
    fi
    if [ -z "$release" ]; then release=$old
    elif [ "$release" != "$old" ]; then
      echo "ERROR: $name belongs to a different recovery release." >&2
      mismatch=1
    fi
    current=$(installed_version "$name") || current=
    if [ "$current" = "$old" ]; then
      prior=$file
      if check_previous "$arch" "$TMPDIR/pinned-control.tgz" >/dev/null 2>&1; then state='same version and payload'
      else state='same version, installed files or hooks do not match'; mismatch=1; fi
    elif [ -z "$current" ]; then state='not installed or state unconfirmed'; mismatch=1
    else state='different version, manual field and dependency review required'; fi
    echo "$name $old ($arch): $state"
  done < sha256sums
  [ -n "$old_core" ] || { echo 'ERROR: recovery set lacks the core package.' >&2; exit 1; }
  for name in homenet homenet-web luci-app-homenet homenet-access; do
    case "$seen" in *" $name "*) continue ;; esac
    if ! package_status=$(pkg_status "$name"); then
      echo "ERROR: $name installed state unconfirmed." >&2
    elif [ -z "$package_status" ]; then continue
    elif parse_installed >/dev/null; then
      echo "ERROR: $name installed but absent from recovery set." >&2
    else
      echo "ERROR: $name missing from recovery set and local status inconsistent." >&2
    fi
    mismatch=1
  done
  with_config rollback_config && review_idle || exit 1
  [ "$mismatch" = 0 ] || exit 1
  echo 'Verified recovery files. Current settings match. Review dependencies and downgrade compatibility manually.'
)
# Advisory only. Never authorize a restore based on a progress marker.
record_phase() {
  [ -n "$PROTECT$RESUME" ] || return 0
  phase_tmp=$(mktemp "$recovery/.phase.XXXXXX") &&
    printf '%s\n' "$1" >"$phase_tmp" && mv -f "$phase_tmp" "$recovery/phase" || {
    echo "WARNING: cannot record upgrade progress. Recovery: $recovery" >&2
  }
}
check_live() {
  checking=configuration
  with_config check_config installed || return 1
  checking=package-versions
  for pkg do
    name=$(pkg_name "$pkg") || return 1
    [ "$(installed_version "$name")" = "$native_version" ] || return 1
  done
  checking=rpc
  read_status || return 1
  [ "$ok" = "$native_version" ] || return 1
  read_runtime
  checking=running-core
  [ "$need_core" = 0 ] || [ "$runtime" = running ] || return 1
  checking='loaded-configuration'
  [ "$need_config" = 0 ] || [ "$loaded" = loaded ] || return 1
  checking=homenet-media
  [ "$need_media" = 0 ] || media_running || return 1
  checking=access
  check_access || return 1
  checking=web
  check_web
}
resources 2048
if [ "$CHECK_ROLLBACK" = 1 ]; then
  recovery=$RESUME
  check_rollback || { echo 'ERROR: rollback review incomplete or unsafe. No changes made.' >&2; exit 1; }
  exit 0
fi
if [ "$BACKUP_ONLY" = 1 ]; then
  record_previous
  echo 'Backup completed. No packages changed.'
  exit 0
fi
command -v ubus >/dev/null && command -v jsonfilter >/dev/null || { echo "ERROR: missing ubus or jsonfilter" >&2;exit 1; }
with_config schema_gate || { echo 'ERROR: configuration preflight refused. No packages changed.' >&2; exit 1; }
stage_asset "sha256sums"
if [ -n "$OFFLINE$FORWARD" ]; then
  manifest_digest=$(sha256sum "$TMPDIR/sha256sums")
fi
if [ -n "$OFFLINE" ]; then
  [ "${manifest_digest%% *}" = "$OFFLINE_SUM" ] || {
    echo 'ERROR: offline release manifest mismatch. No packages changed.' >&2
    exit 1
  }
fi
if [ -n "$FORWARD" ]; then
  [ "${manifest_digest%% *}" = "$FORWARD" ] || {
    echo 'ERROR: forward release manifest mismatch. No packages changed.' >&2
    exit 1
  }
fi
# Require exactly one digest for each literal filename, before any install.
if bundled "$TMPDIR/sha256sums"; then
  stage_bundle "$ASSET_VERSION" "$TMPDIR/sha256sums" "$OFFLINE" "$TMPDIR" "$TMPDIR/selected.sha256" "$@"
else
  for pkg in "$@"; do
    select_checksum "$pkg" "$TMPDIR/sha256sums" >> "$TMPDIR/selected.sha256"
  done
fi
if [ -n "$RESUME" ]; then
  recovery="$RESUME"
  resume_previous || {
    echo "ERROR: recovery set, target or configuration mismatch. No packages changed." >&2
    exit 1
  }
fi
if [ "$WITH_ACCESS" = 1 ] && access_old; then
  echo 'ERROR: previous access package uses a different interface. Review it separately. No packages changed.' >&2
  exit 1
fi
if ! bundled "$TMPDIR/sha256sums"; then
  for pkg in "$@"; do stage_asset "$pkg"; done
fi
target_inventory
echo "Verifying SHA-256 checksums ..."
(
  cd "$TMPDIR"
  sha256sum -c selected.sha256
)
space_for_packages "$@"
preflight_versions "$@"
need_exit=$(access_state) || { echo 'ERROR: finish the pending exit change or check boot protection. No packages changed.' >&2; exit 1; }
if [ -f "$TMPDIR/required.exit" ]; then need_exit=$(cat "$TMPDIR/required.exit"); fi
check_access || { echo 'ERROR: verify installed Tailscale and the original exit state. No packages changed.' >&2; exit 1; }
(cd "$TMPDIR" && simulate "$@")
install=1
need_core=0 need_config=0 need_media=0 need_web=00
if [ -s "$TMPDIR/required.web" ]; then need_web=$(cat "$TMPDIR/required.web"); fi
if [ -s "$TMPDIR/required.runtime" ]; then
  required_runtime=$(cat "$TMPDIR/required.runtime")
  case "$required_runtime" in 1??) need_core=1 ;; esac
  case "$required_runtime" in ?1?) need_config=1 ;; esac
  case "$required_runtime" in ??1) need_media=1 ;; esac
fi
capture_runtime
if [ -z "$RESUME" ]; then
  record_previous
fi
resources "$required"
if [ "$PREPARE_ONLY" = 1 ]; then
  record_phase prepared
  echo 'Prepared. No packages changed. Keep the recovery directory and Resume SHA256 separately.'
  exit 0
fi
if [ -n "$RESUME$OFFLINE" ]; then
  # A phase marker alone cannot skip or authorize installation.
  install=0
  for pkg do
    name=$(pkg_name "$pkg") || exit 1
    [ "$(installed_version "$name")" = "$native_version" ] || install=1
  done
fi
upgrade_gate || { echo 'ERROR: upgrade, task or transaction busy. No packages changed.' >&2; exit 1; }
# Detect changes during download or preflight before any package write.
check_access || { echo 'ERROR: Tailscale dependency or exit state changed. No packages changed.' >&2; exit 1; }
with_config install_ready || {
  echo "ERROR: live settings changed during upgrade preparation. No packages changed." >&2
  exit 1
}
if [ "$install" = 1 ]; then
  echo "Installing packages via $PM (no --force-* flags) ..."
  record_phase installing
  if ! (cd "$TMPDIR" && commit_packages "$@"); then
    if [ -n "$PROTECT$RESUME" ]; then sync; fi
    echo "ERROR: installation failed. No forced downgrade. Recovery: $recovery" >&2
    exit 1
  fi
  if [ -n "$PROTECT$RESUME" ]; then sync; fi
else
  echo "Target packages already installed. Rechecking files and services."
fi
record_phase checking-files
for pkg do
  check_target "$pkg" || {
    echo "ERROR: installed files differ from $pkg. Recovery: $recovery" >&2
    exit 1
  }
done
retries=0
record_phase checking-services
with_config check_config installed && restore_web || {
  echo 'ERROR: could not confirm configuration and previous console state. Keep the recovery set.' >&2
  exit 1
}
until check_live "$@"; do
  retries=$((retries+1))
  if [ "$retries" -ge 5 ]; then
    case "$checking" in running-core|loaded-configuration|homenet-media)
      echo 'Packages verified. Previously active service not confirmed. Keep the recovery set.' >&2 ;;
    esac
    echo "ERROR: post-install verification failed at $checking. Recovery: $recovery" >&2
    exit 1
  fi
  sleep 2
done
record_phase verified
echo 'Installed versions and running services verified.'
report_local
echo 'DNS and HTTPS: not requested. Optional separate check: --check-only --check-network'
if [ "$(uci -q get homenet_web.main.enabled 2>/dev/null || :)" = 0 ]; then
  echo "Done. The HomeNet console remains disabled."
else
  echo "Done. Open http://<router-LAN-IP>:${port}/ to access the HomeNet console."
fi
