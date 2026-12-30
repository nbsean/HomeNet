#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Disposable rootfs has no procd. Bootstrap's header needs system.board.
case "$1:$2" in
  list:) echo '{"board":{}}' ;;
  call:board) echo '{"hostname":"offline-qa","rootfs_type":"overlayfs"}' ;;
  *) exit 1 ;;
esac
