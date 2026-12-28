# SPDX-License-Identifier: AGPL-3.0-only
#
# Feed package for openwrt/packages. Built from source: the Go binary is
# compiled by the buildroot with golang-package.mk, and the frontend bundle
# (built with Node in the upstream repo) ships as its own pinned download,
# the same approach adguardhome uses for its frontend.

include $(TOPDIR)/rules.mk

PKG_NAME:=netgrip
PKG_VERSION:=0.92.4
PKG_RELEASE:=1

PKG_SOURCE:=$(PKG_NAME)-$(PKG_VERSION).tar.gz
# codeload directly, not the @GITHUB macro: the macro needs a mirror entry
# the buildroot does not ship by default, and without it the download goes
# to sources.openwrt.org, which does not have this package (404, verified
# in the 24.10.5 SDK). The trailing ? is what makes the buildroot name the
# file after PKG_SOURCE instead of the last URL segment.
PKG_SOURCE_URL:=https://codeload.github.com/gnacho/netgrip/tar.gz/v$(PKG_VERSION)?
# Hash of the archive codeload generates from the tag, not of a local build.
# It is only valid while the tag points where it did: this one was re-read
# after the history rewrite of #1417 moved v0.91.1. deploy/check-feed-pins.sh
# re-reads both hashes from their URLs.
PKG_HASH:=5d923b0d8dd95c7714c9aabc638295c691f67c78e0c0ee3bfef24d291e549282
PKG_BUILD_DIR:=$(BUILD_DIR)/netgrip-$(PKG_VERSION)

# Built by deploy/pack-frontend.sh in the upstream repo and published as a
# release asset. This is the hash of the published asset.
FRONTEND_TARBALL:=netgrip-frontend-$(PKG_VERSION).tar.gz
FRONTEND_URL:=https://github.com/gnacho/netgrip/releases/download/v$(PKG_VERSION)/
FRONTEND_HASH:=4b87a236761131d8944432cb8dddfa99e72c2e241ad4b6287c9231ea093e336d

PKG_LICENSE:=AGPL-3.0-only
PKG_LICENSE_FILES:=LICENSE
PKG_MAINTAINER:=Nacho <netgrip@cloudless.club>

# go.mod asks for Go 1.27, and golang/host is still 1.26 on 25.12.
PKG_BUILD_DEPENDS:=golang1.27/host
PKG_BUILD_PARALLEL:=1
PKG_BUILD_FLAGS:=no-mips16

GO_PKG:=github.com/gnacho/netgrip
GO_PKG_BUILD_PKG:=github.com/gnacho/netgrip/cmd/netgrip
GO_PKG_INSTALL_BIN_PATH:=/usr/sbin
# Recursive (=) on purpose: GO_ARCH and GO_ARM come from golang-package.mk,
# included below. packager turns the panel's own updater off.
GO_PKG_LDFLAGS_X=main.version=$(PKG_VERSION) \
	github.com/gnacho/netgrip/internal/modules.releaseArch=$(if $(filter arm,$(GO_ARCH)),armv$(GO_ARM),$(GO_ARCH)) \
	github.com/gnacho/netgrip/internal/modules.packager=openwrt

include $(INCLUDE_DIR)/package.mk
# In openwrt/packages this file lives at net/netgrip/Makefile, so
# ../../lang/golang resolves to the feed's own lang directory. Tested from
# the SDK, where the package sits at package/netgrip and that path is wrong,
# so the absolute feed path is used: it works in both layouts.
include $(TOPDIR)/feeds/packages/lang/golang/golang-package.mk

define Download/netgrip-frontend
  URL:=$(FRONTEND_URL)
  URL_FILE:=$(FRONTEND_TARBALL)
  FILE:=$(FRONTEND_TARBALL)
  HASH:=$(FRONTEND_HASH)
endef
$(eval $(call Download,netgrip-frontend))

define Package/netgrip
  SECTION:=utils
  CATEGORY:=Utilities
  TITLE:=Companion panel for OpenWrt services, with snapshot and rollback
  URL:=https://github.com/gnacho/netgrip
  DEPENDS:=$(GO_ARCH_DEPENDS) @(aarch64||arm||mips||mipsel||x86_64) +ethtool-full +rpcd-mod-rpcsys
endef

define Package/netgrip/description
 NetGrip runs on the router itself and puts a switch in front of the services
 OpenWrt already exposes through rpcd: WireGuard, guest Wi-Fi, SQM, DNS,
 firewall, VLANs and more. Every change takes a config snapshot, is checked,
 and rolls back by itself if the service does not come up. It serves its own
 interface, so it does not need any other runtime.
endef

define Build/Prepare
	$(call Build/Prepare/Default)
	mkdir -p $(PKG_BUILD_DIR)/internal/server
	gzip -dc $(DL_DIR)/$(FRONTEND_TARBALL) | $(HOST_TAR) -C $(PKG_BUILD_DIR)/internal/server $(TAR_OPTIONS)
endef

define Package/netgrip/install
	$(call GoPackage/Package/Install/Bin,$(1))

	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/netgrip.init $(1)/etc/init.d/netgrip

	$(INSTALL_DIR) $(1)/usr/libexec
	$(INSTALL_BIN) ./files/netgrip-restore-rules $(1)/usr/libexec/netgrip-restore-rules

	# The panel does not only serve pages: it starts services the router
	# would not have otherwise, and the code takes these two files for
	# granted. storageServiceReallyInstalled says so in as many words - "the
	# webdav init script ships inside the netgrip package, so it exists on
	# every router that runs the panel" - and without it WebDAV cannot be
	# reported as installed no matter what lighttpd is doing (#826).
	$(INSTALL_BIN) ./files/webdav.init $(1)/etc/init.d/webdav
	# Parental windows live in nftables so they hold with the panel stopped
	# or failing to start, which is the whole point of #1225. The table is
	# loaded at boot by this service (START=21), ahead of the panel; without
	# it the only thing that loads it is the daemon itself, which is exactly
	# the thing the feature does not want to depend on.
	$(INSTALL_BIN) ./files/netgrip-parental.init $(1)/etc/init.d/netgrip-parental

	# Not needed to run - the panel creates the package with `uci -m import`
	# when it is missing - but shipping it makes the options visible in LuCI
	# and keeps the file list the same as the release package's, which is
	# what the drift test compares.
	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./files/netgrip.config $(1)/etc/config/netgrip
endef

define Package/netgrip/conffiles
/etc/config/netgrip
endef

# The default postinst only calls "start", which leaves the old binary running
# after an upgrade.
define Package/netgrip/postinst
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ] && [ "$${PKG_UPGRADE}" = "1" ]; then
	/etc/init.d/netgrip restart
fi
exit 0
endef

# Removing the package unsets nothing by itself: the quota and MAC ACL tables
# would stay loaded until a reboot (#1705). Same step as the release package,
# and not on upgrade: the rules stay loaded while the package is replaced.
define Package/netgrip/prerm
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ]; then
	/etc/init.d/netgrip stop 2>/dev/null || true
	/etc/init.d/netgrip disable 2>/dev/null || true
	/etc/init.d/netgrip-parental disable 2>/dev/null || true
	# opkg runs this on upgrade too, with PKG_UPGRADE=1. The rules stay
	# loaded and webdav stays enabled then: the postinst does not enable it
	# again.
	if [ "$${PKG_UPGRADE}" != "1" ]; then
		# The panel loads its tables again while it runs, so wait for it
		# to exit.
		for _ in 1 2 3 4 5 6 7 8 9 10; do
			pidof netgrip >/dev/null 2>&1 || break
			sleep 1
		done
		/etc/init.d/netgrip-parental stop 2>/dev/null || true
		nft delete table inet netgrip_quota 2>/dev/null || true
		nft delete table netdev netgrip_acl 2>/dev/null || true
		nft delete table bridge netgrip_acl 2>/dev/null || true
		/etc/init.d/webdav stop 2>/dev/null || true
		/etc/init.d/webdav disable 2>/dev/null || true
	fi
fi
exit 0
endef

$(eval $(call BuildPackage,netgrip))
