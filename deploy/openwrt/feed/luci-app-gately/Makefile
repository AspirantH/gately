# OpenWrt 第三方 feed 用法：
#   echo 'src-link gately <本仓库>/deploy/openwrt/feed' >> feeds.conf.default
#   ./scripts/feeds update gately
#   ./scripts/feeds install luci-app-gately
# 选中后一份 luci-app-gately 包同时安装 LuCI 页面、/usr/bin/gately、init 脚本与默认 UCI 配置。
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
  TITLE:=LuCI support for Gately with bundled Gately binary
  DEPENDS:=+luci-base +ca-bundle +jsonfilter
  CONFLICTS:=gately
  REPLACES:=gately
endef

define Package/luci-app-gately/description
LuCI service page for Gately plus the Gately binary. Installing this single package
provides both /usr/bin/gately and the LuCI "Services -> Gately" page.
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
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/gately $(1)/usr/bin/gately
	$(CP) ./files/* $(1)/
endef

define Package/luci-app-gately/preinst
#!/bin/sh
rm -f "$$IPKG_INSTROOT/usr/bin/.gately.arch-keep"
exit 0
endef

define Package/luci-app-gately/postinst
#!/bin/sh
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
/etc/init.d/gately enable
if /etc/init.d/gately running; then
	/etc/init.d/gately restart
else
	/etc/init.d/gately start
fi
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
/etc/init.d/gately disable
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
