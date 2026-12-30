#
# SPDX-License-Identifier: GPL-3.0-or-later
#
# homenet-web - standalone HomeNet web console (Route A).
#
# A dedicated uhttpd instance bound only to the LAN address serves the
# offline SPA from /usr/share/homenet/www and proxies same-origin /ubus
# JSON-RPC to rpcd. Architecture independent; the install list must stay
# identical to the payload staged by the common staging helper (enforced by
# homenet-web/tests/test_homenet_web_pkg.py).
#

include $(TOPDIR)/rules.mk

PKG_NAME:=homenet-web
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

define Package/homenet-web
  SECTION:=net
  CATEGORY:=Network
  TITLE:=HomeNet standalone web console (LAN only)
  DEPENDS:=+uhttpd +uhttpd-mod-ubus +rpcd +homenet
  # Match the package generation, independent of the RPC contract number.
  EXTRA_DEPENDS:=homenet (>= $(HN_CORE_MIN))
  PKGARCH:=all
endef

define Package/homenet-web/description
 Standalone HomeNet web console. A dedicated uhttpd instance listens only on
 the LAN IPv4 address (plus one optional ULA/global IPv6) on port 8090 by
 default, serves an offline single-page app and forwards same-origin /ubus
 calls to rpcd. Fail-closed: without a LAN IPv4 address it does not start.
 Access is split into three rpcd ACL groups: homenet-web (read),
 homenet-web-diag and homenet-web-admin.
endef

define Package/homenet-web/conffiles
/etc/config/homenet_web
endef

define Build/Prepare
	$(call Build/Prepare/Default)
	mkdir -p $(PKG_BUILD_DIR)
	cd .. && python3 -B -c 'from packaging.common.files import ROOT, web_root; import shutil, sys; shutil.copytree(web_root(ROOT) / "homenet-web/www", sys.argv[1])' "$(PKG_BUILD_DIR)/generated"
endef

define Build/Compile
	# Pure script + static file package: nothing to compile.
endef

# v1.5.0: www/ *.js and *.css are stripped by the build-time helper
# ./strip-www.awk (the same file the common staging helper runs, never installed) into
# PKG_BUILD_DIR/www/ and installed from there; a guard failure stops the
# build. $(1)=js|css $(2)=file under www/.
define HomeNetWebStrip
	mkdir -p $(PKG_BUILD_DIR)/www
	awk -v mode=$(1) -v rel=www/$(2) -f ./strip-www.awk $(PKG_BUILD_DIR)/generated/$(2) > $(PKG_BUILD_DIR)/www/$(2)
endef

define Package/homenet-web/install
	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./root/etc/config/homenet_web $(1)/etc/config/homenet_web
	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./root/etc/init.d/homenet-web $(1)/etc/init.d/homenet-web
	$(INSTALL_DIR) $(1)/etc/hotplug.d/iface
	$(INSTALL_DATA) ./root/etc/hotplug.d/iface/90-homenet-web $(1)/etc/hotplug.d/iface/90-homenet-web
	$(INSTALL_DIR) $(1)/usr/share/rpcd/acl.d
	$(INSTALL_DATA) ./root/usr/share/rpcd/acl.d/homenet-web.json $(1)/usr/share/rpcd/acl.d/homenet-web.json
	$(INSTALL_DIR) $(1)/usr/share/doc/homenet-web
	$(INSTALL_DATA) ./assets/NOTICE.md $(1)/usr/share/doc/homenet-web/NOTICE.md
	$(INSTALL_DIR) $(1)/usr/share/homenet/www
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/generated/index.html $(1)/usr/share/homenet/www/index.html
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/generated/asset.txt $(1)/usr/share/homenet/www/asset.txt
	test -s $(PKG_BUILD_DIR)/generated/static.bin
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/generated/static.bin $(1)/usr/share/homenet/www/static.bin
	$(call HomeNetWebStrip,css,app.css)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/app.css $(1)/usr/share/homenet/www/app.css
	$(call HomeNetWebStrip,js,app.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/app.js $(1)/usr/share/homenet/www/app.js
	$(call HomeNetWebStrip,js,page-overview.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/page-overview.js $(1)/usr/share/homenet/www/page-overview.js
	$(call HomeNetWebStrip,js,page-routes.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/page-routes.js $(1)/usr/share/homenet/www/page-routes.js
	$(call HomeNetWebStrip,js,page-inbound.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/page-inbound.js $(1)/usr/share/homenet/www/page-inbound.js
	$(call HomeNetWebStrip,js,page-vps.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/page-vps.js $(1)/usr/share/homenet/www/page-vps.js
	$(call HomeNetWebStrip,js,page-maintenance.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/page-maintenance.js $(1)/usr/share/homenet/www/page-maintenance.js
	$(call HomeNetWebStrip,js,api.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/api.js $(1)/usr/share/homenet/www/api.js
	$(call HomeNetWebStrip,js,qr.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/qr.js $(1)/usr/share/homenet/www/qr.js
	$(call HomeNetWebStrip,js,lang.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/lang.js $(1)/usr/share/homenet/www/lang.js
	$(call HomeNetWebStrip,js,lang-en.js)
	$(INSTALL_DATA) $(PKG_BUILD_DIR)/www/lang-en.js $(1)/usr/share/homenet/www/lang-en.js
endef

# postinst/postrm must stay byte-identical (after $$ -> $) to the scripts
# the common staging helper writes; homenet-web/tests/test_homenet_web_pkg.py enforces that.
define Package/homenet-web/postinst
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] && exit 0
/etc/init.d/rpcd reload || exit $$?
if [ "$${PKG_UPGRADE:-}" = 1 ] || [ -n "$${2:-}" ]; then
	if /etc/init.d/homenet-web status >/dev/null; then
		/etc/init.d/homenet-web restart || exit $$?
	fi
	exit 0
fi
/etc/init.d/homenet-web enable || exit $$?
if /etc/init.d/homenet-web status >/dev/null; then
	/etc/init.d/homenet-web restart
else
	/etc/init.d/homenet-web start
fi
endef

define Package/homenet-web/prerm
#!/bin/sh
[ "$${1:-}" = upgrade ] && exit 0
[ "$${PKG_UPGRADE:-}" = 1 ] && exit 0
[ -n "$${IPKG_INSTROOT}" ] && exit 0
if /etc/init.d/homenet-web status >/dev/null; then
	/etc/init.d/homenet-web stop || exit $$?
fi
/etc/init.d/homenet-web disable
endef

$(eval $(call BuildPackage,homenet-web))
