# shellcheck shell=sh
if [ -n "$LOCAL_FILE$PIN" ]; then
	[ -n "$LOCAL_FILE" ] && [ -n "$PIN" ] || die "--openclash-ipk and --openclash-sha256 go together"
	case "$PIN" in *[!0123456789abcdef]*) die "invalid --openclash-sha256" ;; esac
	[ ${#PIN} -eq 64 ] || die "invalid --openclash-sha256"
	case "$LOCAL_FILE" in /*) ;; *) die "--openclash-ipk must be an absolute path" ;; esac
fi
