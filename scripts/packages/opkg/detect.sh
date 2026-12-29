# shellcheck shell=sh
  if [ -f "${R:-}/usr/lib/opkg/status" ]; then
    if [ -n "$PM" ]; then PM=invalid; else PM=opkg; fi
    command -v opkg >/dev/null 2>&1 || PM=invalid
  elif [ -z "$PM" ] && command -v opkg >/dev/null 2>&1; then
    PM=opkg
  fi
