//go:build windows

package app

import "os/exec"

// detachPackageInstaller 在 Windows 上无需处理：Windows 构建没有 opkg/apk 在线升级，
// 该函数只是为了让交叉编译通过（syscall.SysProcAttr 没有 Setsid 字段）。
func detachPackageInstaller(_ *exec.Cmd) {}
