//go:build !windows

package storage

import (
	"os"
	"path/filepath"
	"testing"
)

// 普通目录的 st_dev 与父目录相同，不应被误判为挂载点。
func TestRCloneMountedPlainDirectory(t *testing.T) {
	dir := t.TempDir()
	if rcloneMounted(dir) {
		t.Fatalf("普通目录不应被识别为挂载点: %s", dir)
	}
	if rcloneMounted("") {
		t.Fatal("空路径不应被识别为挂载点")
	}
}

// 不存在的路径不算挂载点。
func TestRCloneMountedMissingPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nonexistent")
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if rcloneMounted(missing) {
		t.Fatal("不存在的路径不应被识别为挂载点")
	}
}

func TestRCloneMountInfoHas(t *testing.T) {
	data := []byte("25 1 0:24 / / rw,relatime - overlay overlay rw\n" +
		"30 25 0:40 / /mnt/gately\\040drive rw,nosuid - fuse.rclone rclone rw\n")
	if !rcloneMountInfoHas(data, "/mnt/gately drive") {
		t.Fatal("转义后的挂载路径应能匹配")
	}
	if rcloneMountInfoHas(data, "/mnt/other") {
		t.Fatal("不存在的挂载路径不应匹配")
	}
}
