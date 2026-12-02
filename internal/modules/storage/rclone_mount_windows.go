//go:build windows

package storage

// rcloneMounted 在 Windows 上不做 /proc 检查；托管进程状态即可反映挂载情况。
func rcloneMounted(string) bool { return false }

// rcloneUnmount 在 Windows 上由进程退出自动释放挂载盘符，无需 umount。
func rcloneUnmount(string) {}
