include $(TOPDIR)/rules.mk

PKG_NAME:=netgrip
PKG_VERSION:=0.24.0
PKG_RELEASE:=1

PKG_LICENSE:=AGPL-3.0-only
PKG_MAINTAINER:=Nacho <netgrip@cloudless.club>

include $(INCLUDE_DIR)/package.mk

define Package/netgrip
	SECTION:=utils
	CATEGORY:=Utilities
	TITLE:=Lightweight on-router companion panel for OpenWrt
	URL:=https://github.com/gnacho/netgrip
	DEPENDS:=@(aarch64||arm||mips||mipsel||x86_64) +ethtool-full +rpcd-mod-rpcsys
endef

define Package/netgrip/description
	Simple visual panel for OpenWrt: dashboard plus service toggles that
	deploy real configuration with snapshot and rollback.
endef

define Build/Compile
endef

define Package/netgrip/install
	$(INSTALL_DIR) $(1)/usr/sbin
	$(INSTALL_BIN) ./files/usr/sbin/netgrip $(1)/usr/sbin/netgrip
	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/etc/init.d/netgrip $(1)/etc/init.d/netgrip
	$(INSTALL_DIR) $(1)/etc/config
	$(INSTALL_CONF) ./files/etc/config/netgrip $(1)/etc/config/netgrip
	$(INSTALL_DIR) $(1)/usr/libexec
	$(INSTALL_BIN) ./files/usr/libexec/netgrip-restore-rules $(1)/usr/libexec/netgrip-restore-rules
	$(INSTALL_BIN) ./files/usr/libexec/netgrip-heal-register $(1)/usr/libexec/netgrip-heal-register
	# WebDAV (#826): init script for the service the panel configures. It is
	# dormant until webdav.main.enabled=1 and an htpasswd file exist.
	$(INSTALL_DIR) $(1)/etc/init.d
	$(INSTALL_BIN) ./files/etc/init.d/webdav $(1)/etc/init.d/webdav
	# Parental schedules live in nftables so they hold without the panel
	# (#1225). Their own service, so stopping netgrip does not stop them.
	$(INSTALL_BIN) ./files/etc/init.d/netgrip-parental $(1)/etc/init.d/netgrip-parental
endef

define Package/netgrip/conffiles
/etc/config/netgrip
endef

define Package/netgrip/postinst
#!/bin/sh
if [ -z "$${IPKG_INSTROOT}" ]; then
	# apk does not overwrite an existing /etc/init.d script (it stages the
	# new one as .apk-new). The packaged init script must win on upgrades;
	# local customizations live in UCI instead (#210).
	#
	# #210 migration: carry a local -port edit from the old init script
	# into netgrip.main.port so the upgrade does not lose it. The old
	# default (8080) is NOT migrated: 8090 exists precisely to avoid the
	# GL.iNet uhttpd collision.
	if [ -f /etc/init.d/netgrip ]; then
		old_port=$$(sed -n 's/.*-port \([0-9][0-9]*\).*/\1/p' /etc/init.d/netgrip | head -n1)
		if [ -n "$$old_port" ] && [ "$$old_port" != "8080" ] && [ "$$old_port" != "8090" ]; then
			touch /etc/config/netgrip
			grep -q "config panel 'main'" /etc/config/netgrip 2>/dev/null || printf "config panel 'main'\n" >> /etc/config/netgrip
			uci set netgrip.main.port="$$old_port" 2>/dev/null || true
			uci commit netgrip 2>/dev/null || true
		fi
	fi
	if [ -f /etc/init.d/netgrip.apk-new ]; then
		cp /etc/init.d/netgrip.apk-new /etc/init.d/netgrip
		rm -f /etc/init.d/netgrip.apk-new
		chmod 755 /etc/init.d/netgrip
	fi
	# A standalone netpulse agent must not keep running next to netgrip:
	# netgrip embeds the agent, running both is NOT supported. Stop it now;
	# the first netgrip start adopts its config and removes the standalone.
	if [ -f /usr/sbin/netpulse-agent ] || [ -f /etc/init.d/netpulse-agent ]; then
		echo "netgrip: standalone netpulse-agent detected."
		echo "netgrip: netgrip embeds the netpulse agent, running both is NOT supported."
		echo "netgrip: its config will be adopted and the standalone removed on first start."
		if [ -x /etc/init.d/netpulse-agent ]; then
			/etc/init.d/netpulse-agent stop >/dev/null 2>&1 || true
		fi
	fi
	/etc/init.d/netgrip enable 2>/dev/null || true
	/etc/init.d/netgrip-parental enable 2>/dev/null || true
	# An upgrade leaves the parental table loaded; load it only when it is
	# missing.
	nft list table inet netgrip >/dev/null 2>&1 || /etc/init.d/netgrip-parental start 2>/dev/null || true
	/etc/init.d/netgrip restart 2>/dev/null || true
	# Survive sysupgrades: the apk registry does not survive, but the
	# preserved files do, so procd starts the panel on first boot.
	# /etc/netgrip/ keeps the netpulse embedded-agent env across upgrades;
	# the tokens, secret and epoch keep paired phones in (#1929).
	for f in /usr/sbin/netgrip /etc/init.d/netgrip /etc/rc.d/S99netgrip /etc/init.d/netgrip-parental /etc/rc.d/S21netgrip-parental /usr/libexec/netgrip-restore-rules /usr/libexec/netgrip-heal-register /etc/netgrip/ /etc/netgrip.tokens /etc/netgrip.secret /etc/netgrip.epoch /etc/netgrip-lan.json; do
		grep -qxF "$$f" /etc/sysupgrade.conf 2>/dev/null || echo "$$f" >> /etc/sysupgrade.conf
	done
fi
exit 0
endef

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
