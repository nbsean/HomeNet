# shellcheck shell=sh
installed() {
		[ -f "$R/usr/lib/opkg/info/$1.control" ]
}
sigcheck() {
		grep -Eq '^[[:space:]]*option[[:space:]]+check_signature' "$R/etc/opkg.conf" 2>/dev/null
}
install_deps() {
		opkg update >/dev/null || die "opkg update failed"
		# shellcheck disable=SC2086 # MISSING is a closed list of package names
		opkg install $MISSING || die "opkg install failed"
}
verify_optional() {
if [ -n "$LOCAL_FILE" ]; then
	[ -f "$R$LOCAL_FILE" ] || die "--openclash-ipk not found; nothing changed"
	GOT=$(sha256sum < "$R$LOCAL_FILE" | awk '{print $1}')
	[ "$GOT" = "$PIN" ] || die "luci-app-openclash IPK sha256 mismatch (fail closed); nothing changed"
fi
}
install_optional() {
if [ -n "$LOCAL_FILE" ]; then
	if [ "$OPENCLASH" = installed ]; then
		say "luci-app-openclash already installed: local IPK not reinstalled"
	else
		opkg install "$R$LOCAL_FILE" || die "luci-app-openclash install failed"
		OPENCLASH=installed
		say "luci-app-openclash installed from the pinned local IPK"
	fi
fi
}
