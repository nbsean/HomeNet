# shellcheck shell=sh
  if [ -d "${R:-}/lib/apk/db" ]; then
    PM=apk
    command -v apk >/dev/null 2>&1 || PM=invalid
  fi
