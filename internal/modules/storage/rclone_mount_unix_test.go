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
