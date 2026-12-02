//go:build !windows

package storage

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// rcloneMounted 判断挂载点是否已被 FUSE 挂载。
//
// 状态不能只看 rclone 进程是否存活：rclone 可能以 --daemon 方式启动后父进程退出，
// 或者由外部脚本挂载，此时 Supervisor 看到的是“未运行”，但挂载目录实际可用。
// 读取 /proc/self/mountinfo 以内核中的真实挂载为准，避免误报。
func rcloneMounted(mountPoint string) bool {
	if mountPoint == "" {
		return false
	}
	mountPoint = filepath.Clean(mountPoint)
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// 格式：id parent major:minor root mountpoint options optional - fstype source superopts
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if sep < 0 || sep+2 >= len(fields) || unescapeMountPath(fields[4]) != mountPoint {
			continue
		}
		fsType, source := fields[sep+1], fields[sep+2]
		if strings.HasPrefix(fsType, "fuse") || strings.Contains(source, "rclone") || strings.Contains(source, "webdav") {
			return true
		}
	}
	return false
}

// unescapeMountPath 还原 mountinfo 中以八进制转义的路径分隔符。
func unescapeMountPath(s string) string {
	for _, c := range []string{"040", "011", "012", "134"} {
		v, err := strconv.ParseUint(c, 8, 8)
		if err != nil {
			continue
		}
		s = strings.ReplaceAll(s, "\\"+c, string(rune(v)))
	}
	return s
}

// rcloneUnmount 卸载挂载点。先尝试正常 umount，失败（通常是设备忙）时用 lazy umount，
// 避免 OpenWrt 上必须手工执行 umount -l 才能释放挂载点。
func rcloneUnmount(mountPoint string) {
	if !rcloneMounted(mountPoint) {
		return
	}
	if err := exec.Command("umount", mountPoint).Run(); err == nil {
		return
	}
	_ = exec.Command("umount", "-l", mountPoint).Run()
}
