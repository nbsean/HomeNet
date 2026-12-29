#!/bin/sh
if [ -z "$IPKG_INSTROOT" ] && [ -f /etc/homenet/ts-exit-boot ]; then
  /etc/init.d/homenet-access enable || exit 1
  [ "$(/etc/init.d/homenet-access guard_state)" = armed ] || exit 1
  /etc/init.d/homenet-access start observe || exit 1
  /etc/init.d/homenet-access confirm_observer || exit 1
fi
exit 0
