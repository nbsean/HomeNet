#
# SPDX-License-Identifier: GPL-3.0-or-later
#
# luci-app-homenet - HomeNet console in LuCI (embedded homenet-web on LuCI 2, card on LuCI 1).
#
# Architecture independent and SDK friendly so the same definition builds on
# 21.02, 23.05 and 24.10. The install list must stay identical to the payload
# staged by the common staging helper; tests/test_luci_app_homenet.py enforces that parity.
#

include $(TOPDIR)/rules.mk

PKG_NAME:=luci-app-homenet
HN_VERSION:=$(shell python3 ../scripts/packages/catalog.py sdk $(if $(CONFIG_USE_APK),modern,legacy))
ifeq ($(words $(HN_VERSION)),3)
  PKG_VERSION:=$(word 1,$(HN_VERSION))
  PKG_RELEASE:=$(word 2,$(HN_VERSION))
  HN_CORE_MIN:=$(word 3,$(HN_VERSION))
else
  $(error Cannot resolve HomeNet package version)
endif
PKG_LICENSE:=GPL-3.0-or-later
PKG_MAINTAINER:=HomeNet

include $(INCLUDE_DIR)/package.mk

define Package/luci-app-homenet
  SECTION:=luci
  CATEGORY:=LuCI
  SUBMENU:=3. Applications
  TITLE:=HomeNet console in LuCI
  DEPENDS:=+luci-base +rpcd +homenet
  # Match the package generation, independent of the RPC contract number.
  EXTRA_DEPENDS:=homenet (>= $(HN_CORE_MIN))
  PKGARCH:=all
endef

define Package/luci-app-homenet/description
 HomeNet in LuCI: on LuCI 2 the full homenet-web console is shown
 inside the LuCI menu (same-origin frame, the LuCI session is reused); on
 LuCI 1 a status card with the console switch, port and an Open Console
 button. Access is split into three rpcd ACL groups: read (status, audit,
 snapshots, task status, console settings, homenet_web UCI read), diag
 (probe and pull tasks) and admin (sync, apply, rollback and changes).
endef

# Pure POSIX sh + LuCI JS payloads, nothing to compile. The explicit empty
# Build/Compile stops the SDK default from running `make` inside PKG_BUILD_DIR,
# and Build/Prepare creates PKG_BUILD_DIR; the install rules below read ./root
# straight from the package directory and the stripped www/ copies from
# PKG_BUILD_DIR (see HomeNetStrip).
define Build/Prepare
	$(call Build/Prepare/Default)
	mkdir -p $(PKG_BUILD_DIR)
endef

define Build/Compile
	# Pure script package: nothing to compile.
endef

# www/ *.js and *.css are stripped by the shared build-time helper
# ./strip.awk (the same file the common staging helper runs, never installed) into
# PKG_BUILD_DIR/www/ and installed from there; a strip guard failure stops
# the build. $(1)=js|css $(2)=path under htdocs/.
define HomeNetStrip
	mkdir -p $(PKG_BUILD_DIR)/www/$(dir $(2))
	awk -v mode=$(1) -v rel=www/$(2) -f ./strip.awk ./htdocs/$(2) > $(PKG_BUILD_DIR)/www/$(2)
endef

define Package/luci-app-homenet/install
	$(INSTALL_DIR) $(1)/usr/share/rpcd/acl.d
	$(INSTALL_DATA) ./root/usr/share/rpcd/acl.d/luci-app-homenet.json $(1)/usr/share/rpcd/acl.d/luci-app-homenet.json
	$(INSTALL_DIR) $(1)/usr/share/luci/menu.d
	$(INSTALL_DATA) ./root/usr/share/luci/menu.d/luci-app-homenet.json $(1)/usr/share/luci/menu.d/luci-app-homenet.json
	$(INSTALL_DIR) $(1)/www/luci-static/resources/view/homenet
	$(call HomeNetStrip,js,luci-static/resources/view/homenet/console.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/luci-static/resources/view/homenet/console.js $(1)/www/luci-static/resources/view/homenet/console.js
	$(LN) /usr/share/homenet/www $(1)/www/luci-static/resources/homenet-web
	$(INSTALL_DIR) $(1)/usr/lib/lua/luci/controller
	$(INSTALL_DATA) ./root/usr/lib/lua/luci/controller/homenet.lua $(1)/usr/lib/lua/luci/controller/homenet.lua
	$(INSTALL_DIR) $(1)/usr/lib/lua/luci/view/homenet
	$(INSTALL_DATA) ./root/usr/lib/lua/luci/view/homenet/overview.htm $(1)/usr/lib/lua/luci/view/homenet/overview.htm
endef

# postinst/prerm/postrm must stay byte-identical (after $$ -> $) to the scripts
# the common staging helper writes; tests/test_luci1_controller_lua.py enforces that.
# LuCI 1 keeps compiled controllers in /tmp/luci-modulecache and the menu index
# in /tmp/luci-indexcache*; drop both so an upgrade never runs stale bytecode.
define Package/luci-app-homenet/postinst
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ]; then
	rm -f /tmp/luci-indexcache*
	rm -rf /tmp/luci-modulecache/*
fi
[ -n "$${IPKG_INSTROOT}" ] || /etc/init.d/rpcd reload
exit 0
endef

define Package/luci-app-homenet/prerm
#!/bin/sh
[ -z "$${IPKG_INSTROOT}" ] || exit 0
link=/www/luci-static/resources/homenet-web
# A package manager can leave a directory link behind or unlink a user's replacement.
# Check before its file pass. A sentinel preserves trailing newlines.
if [ -e "$$link" ] || [ -L "$$link" ]; then
	if [ ! -L "$$link" ] || [ "$$(readlink -n "$$link" && printf .)" != /usr/share/homenet/www. ]; then
		echo "luci-app-homenet: preserve changed $$link; move it aside before removal" >&2
		exit 1
	fi
	[ "$${1:-}" = upgrade ] || rm -f "$$link" || exit 1
fi
exit 0
endef

define Package/luci-app-homenet/postrm
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ]; then
	rm -f /tmp/luci-indexcache*
	rm -rf /tmp/luci-modulecache/*
fi
exit 0
endef

$(eval $(call BuildPackage,luci-app-homenet))
