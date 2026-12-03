//go:build windows

package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wangwanjie/gately/internal/binstall"
	"golang.org/x/sys/windows/registry"
)

// winFspStatus 从注册表读取 WinFsp 的安装目录与版本，与 cgofuse 的查找方式一致。
func winFspStatus() (binstall.Installed, error) {
	for _, key := range []string{`SOFTWARE\WinFsp`, `SOFTWARE\WOW6432Node\WinFsp`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		dir, _, errDir := k.GetStringValue("InstallDir")
		var version string
		if v, _, errVer := k.GetStringValue("Version"); errVer == nil {
			version = strings.TrimPrefix(strings.TrimSpace(v), "v")
		}
		_ = k.Close()
		if errDir == nil && strings.TrimSpace(dir) != "" {
			return binstall.Installed{Present: true, Version: version, Path: dir}, nil
		}
	}
	return binstall.Installed{}, nil
}

// winFspCheck 在开始下载前拒绝非管理员上下文，避免白跑一次查询与下载。
func winFspCheck() error {
	if !binstall.IsAdmin() {
		return errors.New("请以管理员身份运行 Gately 后再安装 WinFsp，或手动访问 https://winfsp.dev/rel/ 安装")
	}
	return nil
}

// installWinFsp 静默安装已下载并校验的官方 MSI。系统驱动必须由提升的管理员进程安装，
// 普通权限下不尝试 UAC 弹窗（Gately 常以服务方式运行，弹窗无人确认）。
func installWinFsp(ctx context.Context, archive, assetName, _ string) error {
	if err := winFspCheck(); err != nil {
		return err
	}
	msi := filepath.Join(filepath.Dir(archive), assetName)
	src, err := os.Open(archive)
	if err != nil {
		return fmt.Errorf("准备 WinFsp 安装包失败: %v", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(msi, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("准备 WinFsp 安装包失败: %v", err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return fmt.Errorf("准备 WinFsp 安装包失败: %v", err)
	}
	if err := dst.Close(); err != nil {
		return fmt.Errorf("准备 WinFsp 安装包失败: %v", err)
	}
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "msiexec.exe")
	if _, err := os.Stat(exe); err != nil {
		exe = "msiexec"
	}
	out, err := exec.CommandContext(ctx, exe, "/i", msi, "/quiet", "/norestart").CombinedOutput()
	if err != nil {
		return fmt.Errorf("安装 WinFsp 失败: %v: %.300s", err, strings.TrimSpace(string(out)))
	}
	st, _ := winFspStatus()
	if !st.Present {
		return errors.New("WinFsp 安装结束，但未检测到安装信息，请重启 Gately 后重试")
	}
	return nil
}

// uninstallWinFsp 不自动卸载驱动：WinFsp 带内核组件，卸载可能要求重启且影响其他程序。
func uninstallWinFsp() error {
	return errors.New("WinFsp 需要从 Windows 的“应用和功能”中卸载")
}
