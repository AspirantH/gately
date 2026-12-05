//go:build windows

package storage

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// rcloneMounted 在 Windows 上不做 /proc 检查；托管进程状态即可反映挂载情况。
func rcloneMounted(string) bool { return false }

// rcloneUnmount 在 Windows 上由进程退出自动释放挂载盘符，无需 umount。
func rcloneUnmount(string) {}

// rcloneMountTableHas 在 Windows 上没有 /proc 挂载表，盘符释放由进程状态反映。
func rcloneMountTableHas(string) bool { return false }

func rcloneMountInfoHas([]byte, string) bool { return false }

// winFspInstalled 按 cgofuse 的方式从注册表读取 WinFsp 安装信息：
// 64 位安装在 SOFTWARE\WinFsp，32 位安装在 SOFTWARE\WOW6432Node\WinFsp。
func winFspAvailable() bool {
	for _, key := range []string{`SOFTWARE\WinFsp`, `SOFTWARE\WOW6432Node\WinFsp`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		_, _, err = k.GetStringValue("InstallDir")
		_ = k.Close()
		if err == nil {
			return true
		}
	}
	return false
}

// rclonePreflight 在 Windows 上提前拦截缺少 WinFsp 的情况：rclone 会以
// "cgofuse: cannot find winfsp" 退出 1，Supervisor 会无限重启且界面只显示
// exit status 1，用户很难看出需要先安装 WinFsp。
func rclonePreflight() error {
	if !winFspAvailable() {
		return errors.New("Windows 上 rclone 挂载需要 WinFsp，请先安装 https://winfsp.dev/rel/ 后重试")
	}
	return nil
}
