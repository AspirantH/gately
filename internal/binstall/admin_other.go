//go:build !windows

package binstall

// IsAdmin 在非 Windows 平台无意义，系统组件安装只在 Windows 使用。
func IsAdmin() bool { return false }
