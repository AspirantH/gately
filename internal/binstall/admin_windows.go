//go:build windows

package binstall

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// IsAdmin 判断当前进程是否处于提升（管理员）上下文。
// 安装 WinFsp 这类系统组件需要写系统目录和注册驱动，普通权限必然失败。
func IsAdmin() bool {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	var elevation struct {
		IsElevated uint32
	}
	var ret uint32
	err := windows.GetTokenInformation(token, windows.TokenElevation,
		(*byte)(unsafe.Pointer(&elevation)), uint32(unsafe.Sizeof(elevation)), &ret)
	return err == nil && elevation.IsElevated != 0
}
