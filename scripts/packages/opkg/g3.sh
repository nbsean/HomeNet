# SPDX-License-Identifier: GPL-3.0-or-later
# shellcheck shell=bash
. "$ROOT/scripts/packages/opkg/limits.conf"
echo "== gate 3: homenet IPK per arch: <=$HOMENET_IPK_MAX B, payload == MANIFEST, sha256 == repo originals (incl. /usr/share/doc/homenet notices)"
PKG_REL=$(python3 scripts/packages/catalog.py sdk legacy | cut -d" " -f2)
[ -n "$PKG_REL" ] || { echo "FAIL: missing package revision"; exit 1; }
build_and_check() {
  pkgarch="$1"; bin="$2"
  out="$TMP/ipk-$pkgarch"
  sh "$PKG/build-ipk.sh" "$pkgarch" "$bin" "$out"
  ipk="$out/homenet_$(cat VERSION)-${PKG_REL}_${pkgarch}.ipk"
  sz=$(stat -c%s "$ipk")
  echo "homenet_$(cat VERSION)-${PKG_REL}_${pkgarch}.ipk size: $sz bytes ($(awk -v s="$sz" 'BEGIN{printf "%.2f", s/1048576}') MiB)"
  [ "$sz" -le "$HOMENET_IPK_MAX" ] || { echo "FAIL: $pkgarch IPK exceeds $HOMENET_IPK_MAX B"; exit 1; }
  x="$out/x"; mkdir -p "$x/outer" "$x/root" "$x/ctrl"
  tar -xzf "$ipk" -C "$x/outer"
  tar -xzf "$x/outer/control.tar.gz" -C "$x/ctrl"
  tar -xzpf "$x/outer/data.tar.gz" -C "$x/root"
  (cd "$x/root" && find . -mindepth 1 -type d -printf '%m %P\n') > "$x/dirs"
  while read -r mode dir; do
    case "$dir" in
      etc/homenet|etc/homenet/keys.d) expected=700 ;;
      *) expected=755 ;;
    esac
    [ "$mode" = "$expected" ] || { echo "FAIL: $pkgarch /$dir mode $mode, want $expected"; exit 1; }
  done < "$x/dirs"
  # Keep the SDK and the standalone package lifecycle identical, including
  # Make's doubled dollars in the upgrade argument and the cron marker.
  for hook in postinst prerm; do
    sh -n "$x/ctrl/$hook"
    awk -v hook="$hook" '$0=="define Package/homenet/" hook {found=1; next}
      found && $0=="endef" {exit}
      found {gsub(/\$\$/, "$"); print}' "$PKG/Makefile" > "$x/$hook.expected"
    diff -u "$x/$hook.expected" "$x/ctrl/$hook"
  done
  cat "$x/ctrl/control"
  grep -qx "Architecture: $pkgarch" "$x/ctrl/control" || { echo "FAIL: $pkgarch control Architecture"; exit 1; }
  if [ -n "$sh_dep" ]; then
    grep -qx "Depends: $sh_dep" "$x/ctrl/control" || { echo "FAIL: $pkgarch control Depends"; exit 1; }
  else
    ! grep -q '^Depends:' "$x/ctrl/control" || { echo "FAIL: $pkgarch control must not declare Depends"; exit 1; }
  fi
  ! grep -qi 'bash' "$x/ctrl/control" || { echo "FAIL: $pkgarch depends on bash"; exit 1; }
  got=$(cd "$x/root" && find . \( -type f -o -type l \) | sed 's#^\./##' | LC_ALL=C sort)
  want=$(awk '{print $2}' "$TMP/manifest.txt" | LC_ALL=C sort)
  [ "$got" = "$want" ] || { echo "FAIL: $pkgarch payload differs from MANIFEST"; echo "$got"; exit 1; }
  while read -r mode dst src; do
    if [ "$mode" = symlink ]; then
      [ -L "$x/root/$dst" ] && [ "$(readlink "$x/root/$dst")" = "$src" ] || {
        echo "FAIL: $pkgarch /$dst must link to $src"; exit 1;
      }
      continue
    fi
    [ ! -L "$x/root/$dst" ] || { echo "FAIL: unexpected link /$dst"; exit 1; }
    ref=$(payload_reference "$src" "$bin")
    a=$(sha256sum "$x/root/$dst" | awk '{print $1}')
    b=$(sha256sum "$ref" | awk '{print $1}')
    m=$(stat -c '%a' "$x/root/$dst")
    if [ "$a" = "$b" ]; then verdict=SHA256_MATCH; else verdict=SHA256_MISMATCH; fi
    printf '%s  /%s  mode=%s  %s\n' "$a" "$dst" "$m" "$verdict"
    [ "$a" = "$b" ] || { echo "FAIL: /$dst sha256 differs from $src"; exit 1; }
    [ "0$m" = "$mode" ] || { echo "FAIL: /$dst mode $m, want $mode"; exit 1; }
  done < "$TMP/manifest.txt"
  [ "$(cat "$x/root/$KEEPD_DST")" = "/etc/homenet/" ] && [ "$(wc -l < "$x/root/$KEEPD_DST")" -eq 1 ] \
    || { echo "FAIL: $pkgarch /$KEEPD_DST must contain exactly /etc/homenet/"; exit 1; }
  # notices: present, non-empty, byte-identical to the repository root files
  # (the sha256 loop above already compared them; this names the requirement).
  for n in LICENSE THIRD_PARTY_NOTICES.md; do
    [ -s "$x/root/$DOC_PREFIX$n" ] && cmp -s "$x/root/$DOC_PREFIX$n" "$ROOT/$n" \
      || { echo "FAIL: $pkgarch /$DOC_PREFIX$n missing or differs from $n"; exit 1; }
  done
}
build_and_check aarch64_cortex-a53 "$TMP/homenet-arm64"
build_and_check x86_64 "$TMP/homenet-amd64"
# parameterised PKGARCH (blueprint §1.3 cross matrix)
build_and_check aarch64_generic "$TMP/homenet-arm64"
build_and_check aarch64_cortex-a53_neon-vfpv4 "$TMP/homenet-arm64" # v1.4.1: OpenWrt 23.05 IPQ53xx (e.g. some GL.iNet models)
