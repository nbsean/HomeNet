#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Input is passed on stdin only. No checkout, module cache or git credentials
# are mounted into the signing process. The key never crosses a disk mount.
set -euo pipefail
t=$RUNNER_TEMP
case "$1" in access|remaining) ;; *) exit 2 ;; esac
(cd "$t/tools" && sha256sum -c "$GITHUB_WORKSPACE/packaging/apk/toolchain.lock" >/dev/null)
docker run -i --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
  --user "$(id -u):$(id -g)" --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m \
  -v "$t/tools:/tools:ro" -v "$t/keys:/keys:ro" -v "$t/input:/input" \
  -v "$t/$1/unsigned:/unsigned:ro" -w /input -e "PHASE=$1" "$IMAGE" sh -ec '
    umask 077
    cat >/tmp/signing
    openssl pkey -in /tmp/signing -passin pass: -pubout | cmp - /keys/homenet.pub
    sha256sum -c /unsigned
    if [ "$PHASE" = access ]; then
      set -- homenet-access-*.apk
      test "$#" = 3
    else
      set -- homenet-[0-9]*.apk homenet-web-*.apk luci-app-homenet-*.apk
      test "$#" = 5
    fi
    test "$(wc -l </unsigned)" = "$#"
    for f do
      test -f "$f" && test ! -L "$f" || exit 1
      sha256sum "$f" | grep -Fx -f /unsigned >/dev/null
      # Only freshly double-built unsigned inputs enter adbsign. Verification
      # below and all later consumers use the sole pinned public key.
      /tools/bin/apk --no-network adbsign --allow-untrusted --reset-signatures --sign-key /tmp/signing "$f"
      chmod 644 "$f"
    done
    /tools/bin/apk --no-network --keys-dir /keys verify ./*.apk'
