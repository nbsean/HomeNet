		--openclash-ipk)
			[ $# -ge 2 ] || die "missing value for --openclash-ipk"
			LOCAL_FILE=$2; shift 2 ;;
		--openclash-sha256)
			[ $# -ge 2 ] || die "missing value for --openclash-sha256"
			PIN=$2; shift 2 ;;
