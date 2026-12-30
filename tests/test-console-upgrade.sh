#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Exercise only the console state functions. No package writes or service calls.
set -eu
TMPDIR=$(mktemp -d)
trap 'rm -rf "$TMPDIR"' EXIT
if [ -z "${HN_GENERATED_ROOT+x}" ]; then
  HN_GENERATED_ROOT="$TMPDIR/generated"
  python3 -B scripts/release/prepare.py --source-root "$PWD" --output-root "$HN_GENERATED_ROOT" --only scripts
fi
export TMPDIR
sed -n '/^instance_running() {/,/^}/p; /^restore_web() {/,/^}/p; /^capture_runtime() {/,/^}/p' "$HN_GENERATED_ROOT/scripts/install-openwrt.sh" > "$TMPDIR/functions"
. "$TMPDIR/functions"
web_init=$TMPDIR/service
cat > "$web_init" <<'EOF'
#!/bin/sh
case "$1" in
  enabled) test -e "$TMPDIR/$1" ;;
  running) [ "${2:-}" = "$instance" ] && test -e "$TMPDIR/running" ;;
  enable) touch "$TMPDIR/enabled" ;;
  start) test ! -e "$TMPDIR/running" && touch "$TMPDIR/running" ;;
  *) exit 1 ;;
esac
EOF
chmod 700 "$web_init"
installed_version() { [ "$1" = homenet-web ]; }
uci() { echo "$option"; }
for instance in homenet-web ''; do
  export instance
  for state in 00 01 10 11; do
    for option in 1 0; do
      rm -f "$TMPDIR/enabled" "$TMPDIR/running"
      case "$state" in 1?) touch "$TMPDIR/enabled" ;; esac
      case "$state" in ?1) touch "$TMPDIR/running" ;; esac
      need_web=00
      capture_runtime
      [ "$need_web" = "$state" ]
      # Public rc.3 unconditionally disabled and stopped during removal.
      rm -f "$TMPDIR/enabled" "$TMPDIR/running"
      restore_web
      restore_web
      case "$state" in
        1?) test -f "$TMPDIR/enabled" ;;
        *) test ! -f "$TMPDIR/enabled" ;;
      esac
      case "$state$option" in
        ?11) test -f "$TMPDIR/running" ;;
        *) test ! -f "$TMPDIR/running" ;;
      esac
    done
  done
done
echo 'Console state: all eight combinations passed twice for both instance selectors'
