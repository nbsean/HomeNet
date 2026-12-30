#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# Rebuild only from the pinned source archive. Neither builder sees a signing key.
set -euo pipefail
t=$RUNNER_TEMP
phase=$1
case "$phase" in
  access) mkdir "$t/input" ;;
  remaining) test -s "$t/input/access.sha256" ;;
  *) exit 2 ;;
esac
sde=$(cat "$t/sde")
mkdir "$t/$phase"
pids=()
for n in A B; do
  out="$t/$phase/$n"
  mkdir "$out"
  chmod g+rwx "$out"
  docker run --group-add "$(id -g)" --rm --network none --cap-drop ALL --security-opt no-new-privileges \
    -v "$t/tools:/tools:ro" -v "$t/keys:/keys:ro" -v "$t/input:/input:ro" \
    -v "$t/generated-$n:/generated:ro" -e HN_GENERATED_ROOT=/generated -v "$t/src.tar:/src.tar:ro" -v "$t/gomod:/gomod:ro" -v "$out:/out" \
    -e HOME=/tmp -e GOCACHE=/tmp/go-build -e GOMODCACHE=/gomod \
    -e HN_APK=/tools/bin/apk -e HN_APK_KEYS=/keys -e HN_SIGNED_INPUTS=/input \
    -e "HN_UNSIGNED_STAGE=$phase" -e "SDE=$sde" "$IMAGE" sh -ec '
      mkdir /tmp/src; cd /tmp/src; tar --no-same-owner -xf /src.tar
      sh scripts/release/release-build.sh /tmp/src /out "$SDE"' > "$out.log" 2>&1 &
  pids+=("$!")
done
status=0
for pid in "${pids[@]}"; do wait "$pid" || status=1; done
cat "$t/$phase/"*.log
test "$status" = 0
cd "$t/$phase"
diff -qr A B
# The second pass regenerates Access from source and verifies the signed bytes.
if [ "$phase" = remaining ]; then
  cmp "$t/input/access.sha256" <(grep '  homenet-access-' A/unsigned.txt)
  for f in A/homenet-access-*.apk; do cmp "$f" "$t/input/${f##*/}"; done
  grep -v '  homenet-access-' A/unsigned.txt > unsigned
  cp A/unsigned.txt "$t/input/unsigned.txt"
else
  cp A/unsigned.txt unsigned
  cp unsigned "$t/input/access.sha256"
fi
(cd A && sha256sum -c ../unsigned)
for f in A/*.apk; do
  name=${f##*/}
  if [ "$phase" = remaining ] && [[ "$name" == homenet-access-* ]]; then continue; fi
  test ! -e "$t/input/$name"
  cp "$f" "$t/input/$name"
done
echo "Unsigned $phase builds match"
