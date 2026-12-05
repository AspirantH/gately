//go:build !windows

package storage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// rcloneMounted 判断挂载点是否真的挂载了文件系统。
//
// 用 st_dev 比较：挂载点的设备号与其父目录不同。这比解析 /proc/self/mountinfo 可靠，
// 不受 mount namespace、路径转义、rclone 以 --daemon 启动或外部脚本挂载的影响，
// 也不会把 Supervisor 的进程状态误当成挂载状态。
func rcloneMounted(mountPoint string) bool {
	if mountPoint == "" {
		return false
	}
	mountPoint = filepath.Clean(mountPoint)
	parent := filepath.Dir(mountPoint)
	if parent == mountPoint {
		return false
	}
	var st, pst syscall.Stat_t
	if err := syscall.Stat(mountPoint, &st); err != nil {
		return false
	}
	if err := syscall.Stat(parent, &pst); err != nil {
		return false
	}
	return st.Dev != pst.Dev
}

// rcloneUnmount 卸载挂载点。无条件尝试：先正常 umount，失败（通常是设备忙）时用
// umount -l（lazy），避免 OpenWrt 上必须手工执行 umount -l 才能释放挂载点。
// 不能先用 rcloneMounted 判断，否则状态探测失败时永远不会执行卸载。
func rcloneUnmount(mountPoint string) {
	if mountPoint == "" {
		return
	}
	mountPoint = filepath.Clean(mountPoint)
	if mountPoint == "/" || mountPoint == "." {
		return
	}
	if err := exec.Command("umount", mountPoint).Run(); err == nil {
		return
	}
	_ = exec.Command("umount", "-l", mountPoint).Run()
}

var mountInfoUnescaper = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")

// rcloneMountTableHas 从内核挂载表判断路径是否仍然挂载。stat 在 FUSE 断开时
// 会直接返回 ENOTCONN，看起来像“没挂载”，因此卸载等待必须看挂载表。
func rcloneMountTableHas(mountPoint string) bool {
	if mountPoint == "" {
		return false
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	return rcloneMountInfoHas(data, mountPoint)
}

func rcloneMountInfoHas(data []byte, mountPoint string) bool {
	mountPoint = filepath.Clean(mountPoint)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if filepath.Clean(mountInfoUnescaper.Replace(fields[4])) == mountPoint {
			return true
		}
	}
	return false
}

// rclonePreflight 在非 Windows 平台无需额外依赖。
func rclonePreflight() error { return nil }
