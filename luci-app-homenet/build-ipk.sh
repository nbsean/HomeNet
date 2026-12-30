#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
set -eu
exec sh "${HN_IPK_DRIVER:?provide the assembly build driver}" luci-app-homenet "$@"
