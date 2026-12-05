# OpenWrt 第三方 feed 用法：
#   echo 'src-link gately <本仓库>/deploy/openwrt/feed' >> feeds.conf.default
#   ./scripts/feeds update gately
#   ./scripts/feeds install luci-app-gately
#   ./scripts/feeds install luci-i18n-gately-ja     # 其它语言按需选择
# 该 feed 包仅为方便把 Gately 集成到自编译 OpenWrt 固件；安装内容、init 调用、维护脚本与
# 说明文字尽量与发布包的 gately + luci-app-gately 保持一致。
# luci-app-gately 安装 LuCI 页面、/usr/bin/gately、init 脚本与默认 UCI 配置；
# 翻译拆成 luci-i18n-gately-*，基础包默认依赖简体中文包，无需额外选择。
# 注意：这些包只控制 LuCI 页面翻译；Gately 二进制内嵌的 Web 界面语言由二进制构建档位决定。
include $(TOPDIR)/rules.mk

PKG_NAME:=luci-app-gately
PKG_VERSION:=0.7.4.3
PKG_RELEASE:=1
PKG_MAINTAINER:=Gately <https://github.com/wangwanjie/gately>
PKG_LICENSE:=Apache-2.0

# 一份包同时提供 LuCI 页面与 gately 二进制，二进制来自同版本 release 的 linux tar.gz，
# 避免 OpenWrt 构建环境额外安装 Go 工具链。PKG_SOURCE 按目标架构选择，因此本包不是 all/noarch。
GATELY_GOARCH:=$(shell case "$(ARCH)" in \
	x86_64) echo amd64 ;; \
	aarch64_*) echo arm64 ;; \
	arm_cortex-a*_* ) echo arm ;; \
	mipsel_*) echo mipsle ;; \
	mips_*) echo mips ;; \
	riscv64*) echo riscv64 ;; \
	*) echo unsupported ;; \
	esac)
PKG_SOURCE:=gately_v$(PKG_VERSION)_linux_$(GATELY_GOARCH).tar.gz
PKG_SOURCE_URL:=https://github.com/AspirantH/gately/releases/download/v$(PKG_VERSION)
# 对应 release/checksums.txt，按目标架构选择，避免下载被替换
PKG_HASH:=2ff02df7f45d6f25d1468a709af0d3e53362f02ad4eebf7f2cd3c45fb0381102
ifeq ($(GATELY_GOARCH),arm)
  PKG_HASH:=d77b6a13bef22a76acc5ad781b69df94b75b616645e0e3e55c64c773576a6897
endif
ifeq ($(GATELY_GOARCH),arm64)
  PKG_HASH:=f58e7779b8eedd60821f4b6e30083baefc247020665ce59a6b684ccc06b644c3
endif
ifeq ($(GATELY_GOARCH),mips)
  PKG_HASH:=59b73d229f04130ca074bab42c7f000d64de7cc727b7e96c8739495827545f3e
endif
ifeq ($(GATELY_GOARCH),mipsle)
  PKG_HASH:=074ebf3c2b77be7ab5233f72d96c0e01c0df1adb9ad1701a74087cfe75eae06f
endif
ifeq ($(GATELY_GOARCH),riscv64)
  PKG_HASH:=0813400f54c58b833cc22e0475404683c2d61f2cb2bfa82d00ecc81a5302c85f
endif

include $(INCLUDE_DIR)/package.mk

define Package/luci-app-gately
  SECTION:=luci
  CATEGORY:=LuCI
  SUBMENU:=3. Applications
  TITLE:=Gately - open-source network gateway with LuCI
  DEPENDS:=+luci-base +luci-i18n-gately-zh-cn +ca-bundle +jsonfilter
  CONFLICTS:=gately
  REPLACES:=gately
endef

define Package/luci-app-gately/description
Open-source network gateway: port forwarding, reverse proxy, DDNS, ACME certificates,
WAF and more. Web UI on port 16680; config in /etc/gately.
LuCI support for Gately: service status, start / stop, start on boot, admin port and
a shortcut to the Gately admin interface. Simplified Chinese LuCI translation is
selected by default; install other luci-i18n-gately-* packages only if needed.
endef

define Package/luci-app-gately/conffiles
/etc/config/gately
endef

define Build/Prepare
	[ "$(GATELY_GOARCH)" != "unsupported" ] || { echo "luci-app-gately: unsupported OpenWrt ARCH $(ARCH)" >&2; exit 1; }
	mkdir -p $(PKG_BUILD_DIR)
	$(TAR) -xzf $(DL_DIR)/$(PKG_SOURCE) -C $(PKG_BUILD_DIR)
endef

define Build/Compile
endef

define Package/luci-app-gately/install
	$(INSTALL_DIR) $(1)/usr/bin $(1)/etc/init.d $(1)/etc/config
	$(INSTALL_DIR) $(1)/lib/upgrade/keep.d $(1)/usr/libexec/rpcd
	$(INSTALL_DIR) $(1)/usr/share/luci/menu.d $(1)/usr/share/rpcd/acl.d
	$(INSTALL_DIR) $(1)/www/luci-static/resources/view/gately
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/gately $(1)/usr/bin/gately
	# 不复制 files/usr/lib/lua/luci/i18n，翻译由 luci-i18n-gately-* 单独安装
	$(CP) ./files/etc/. $(1)/etc/
	$(CP) ./files/lib/. $(1)/lib/
	$(CP) ./files/usr/libexec/. $(1)/usr/libexec/
	$(CP) ./files/usr/share/. $(1)/usr/share/
	$(CP) ./files/www/. $(1)/www/
endef

define Package/luci-app-gately/preinst
#!/bin/sh
rm -f "$$IPKG_INSTROOT/usr/bin/.gately.arch-keep"
exit 0
endef

define Package/luci-app-gately/postinst
#!/bin/sh
# UCI 配置 /etc/config/gately 只在缺失时创建，升级时不会覆盖用户在 LuCI 中的设置
if [ ! -f "$$IPKG_INSTROOT/etc/config/gately" ]; then
	mkdir -p "$$IPKG_INSTROOT/etc/config"
	printf "\nconfig gately 'main'\n" >"$$IPKG_INSTROOT/etc/config/gately"
fi
# 打进固件（设置了 IPKG_INSTROOT）时只建立开机自启链接，不在构建机启动服务
if [ -n "$$IPKG_INSTROOT" ]; then
	mkdir -p "$$IPKG_INSTROOT/etc/rc.d"
	ln -sf ../init.d/gately "$$IPKG_INSTROOT/etc/rc.d/S99gately"
	ln -sf ../init.d/gately "$$IPKG_INSTROOT/etc/rc.d/K10gately"
	exit 0
fi
# 清掉 LuCI 菜单与模块缓存并通知 rpcd，新菜单与权限立即生效
rm -f /tmp/luci-indexcache /tmp/luci-indexcache.*
rm -rf /tmp/luci-modulecache/
killall -HUP rpcd 2>/dev/null
# 正在运行（升级或覆盖手动部署的程序）时重启以换上新程序，否则直接启动
start_or_restart() {
	if /etc/init.d/gately running; then
		/etc/init.d/gately restart
	else
		/etc/init.d/gately start
	fi
}
# 升级时（opkg 设置 PKG_UPGRADE=1）保留用户的开机自启选择：已停用且未运行的服务不重新启用、不启动
if [ "$$PKG_UPGRADE" = 1 ]; then
	if /etc/init.d/gately running || /etc/init.d/gately enabled; then
		start_or_restart
	fi
	exit 0
fi
/etc/init.d/gately enable
start_or_restart
echo "gately: 已启动，管理界面 http://<路由器地址>:16680，默认账号 admin，默认密码 gately.cn；可在 LuCI「服务 → Gately」中管理"
exit 0
endef

define Package/luci-app-gately/prerm
#!/bin/sh
rm -f "$$IPKG_INSTROOT/usr/bin/.gately.arch-keep"
if [ -n "$$IPKG_INSTROOT" ]; then
	rm -f "$$IPKG_INSTROOT/etc/rc.d/S99gately" "$$IPKG_INSTROOT/etc/rc.d/K10gately"
	exit 0
fi
/etc/init.d/gately running && /etc/init.d/gately stop
# 升级时不取消开机自启；卸载时一并取消。配置目录 /etc/gately 保留，需要时手动删除
[ "$$PKG_UPGRADE" = 1 ] || /etc/init.d/gately disable
exit 0
endef

define Package/luci-app-gately/postrm
#!/bin/sh
[ -n "$$IPKG_INSTROOT" ] && exit 0
rm -f /tmp/luci-indexcache /tmp/luci-indexcache.* /tmp/luci-gately-version
rm -rf /tmp/luci-modulecache/
killall -HUP rpcd 2>/dev/null
exit 0
endef

$(eval $(call BuildPackage,luci-app-gately))

# LuCI 翻译包：每个语言一个独立 ipk，只包含对应的 gately.<lang>.lmo。
# PKGARCH:=all，依赖 luci-base；luci-app-gately 默认选中 zh-cn，其它语言按需追加。
define LuciGatelyTranslation
  define Package/luci-i18n-gately-$(1)
    SECTION:=luci
    CATEGORY:=LuCI
    SUBMENU:=3. Applications
    TITLE:=Gately LuCI translation ($(2))
    DEPENDS:=+luci-base
    PKGARCH:=all
  endef

  define Package/luci-i18n-gately-$(1)/description
LuCI support for Gately: service status, start / stop, start on boot, admin port and
a shortcut to the Gately admin interface. $(2) translation.
  endef

  define Package/luci-i18n-gately-$(1)/install
	$$(INSTALL_DIR) $$(1)/usr/lib/lua/luci/i18n
	$$(INSTALL_DATA) ./files/usr/lib/lua/luci/i18n/gately.$(1).lmo $$(1)/usr/lib/lua/luci/i18n/gately.$(1).lmo
  endef

  define Package/luci-i18n-gately-$(1)/postinst
#!/bin/sh
[ -n "$$$$IPKG_INSTROOT" ] && exit 0
rm -f /tmp/luci-indexcache /tmp/luci-indexcache.*
rm -rf /tmp/luci-modulecache/
killall -HUP rpcd 2>/dev/null
exit 0
  endef

  define Package/luci-i18n-gately-$(1)/postrm
#!/bin/sh
[ -n "$$$$IPKG_INSTROOT" ] && exit 0
rm -f /tmp/luci-indexcache /tmp/luci-indexcache.*
rm -rf /tmp/luci-modulecache/
killall -HUP rpcd 2>/dev/null
exit 0
  endef

  $$(eval $$(call BuildPackage,luci-i18n-gately-$(1)))
endef

$(eval $(call LuciGatelyTranslation,zh-cn,Simplified Chinese))
$(eval $(call LuciGatelyTranslation,zh-tw,Traditional Chinese))
$(eval $(call LuciGatelyTranslation,ja,Japanese))
$(eval $(call LuciGatelyTranslation,ko,Korean))
$(eval $(call LuciGatelyTranslation,de,German))
$(eval $(call LuciGatelyTranslation,es,Spanish))
$(eval $(call LuciGatelyTranslation,fr,French))
$(eval $(call LuciGatelyTranslation,ru,Russian))
$(eval $(call LuciGatelyTranslation,pt-br,Portuguese Brazil))
