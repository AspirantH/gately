//go:build !windows

package app

import (
	"os/exec"
	"syscall"
)

// detachPackageInstaller 让 opkg/apk 安装进程脱离本进程会话，
// 安装脚本重启服务（进而停止 Gately）后它仍能继续运行并清理安装包。
func detachPackageInstaller(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
