# shellcheck shell=sh
installed() {
		grep -qx "P:$1" "$R/lib/apk/db/installed" 2>/dev/null
}
sigcheck() {
		[ -d "$R/etc/apk/keys" ] && [ -n "$(ls -A "$R/etc/apk/keys" 2>/dev/null)" ]
}
install_deps() {
		apk update >/dev/null || die "apk update failed"
		# shellcheck disable=SC2086 # MISSING is a closed list of package names
		apk add $MISSING || die "apk add failed"
}
verify_optional() { [ -z "$LOCAL_FILE" ] || die "local package not accepted on apk; nothing changed"; }
install_optional() { :; }
