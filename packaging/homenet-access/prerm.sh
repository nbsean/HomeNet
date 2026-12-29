#!/bin/sh
if [ "$1" = upgrade ] || [ "$PKG_UPGRADE" = 1 ]; then exit 0; fi
if [ -e "$IPKG_INSTROOT/etc/homenet/ts-exit-boot" ] || [ -e "$IPKG_INSTROOT/etc/homenet/ts-exit-pending" ]; then
  echo 'Stop advertising the HomeNet Tailscale exit before removal.' >&2
  exit 1
fi
[ -n "$IPKG_INSTROOT" ] || /etc/init.d/homenet-access disable
