package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wangwanjie/gately/internal/config"
	"github.com/wangwanjie/gately/internal/logbuf"
)

// 首启从磁盘加载配置直接启动 rclone 时，挂载目录可能尚不存在。
// rcloneSpecLocked 应按配置中的任意挂载点补齐目录，无需手工在界面编辑保存一次。
func TestRCloneSpecCreatesMountPointOnStart(t *testing.T) {
	root := t.TempDir()
	store, err := config.Open(filepath.Join(root, "conf"))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "rclone")
	if err := os.WriteFile(bin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &Module{store: store, logs: logbuf.New(100, nil)}
	m.cfg.Install.Binary = bin
	m.cfg.Install.CacheDir = filepath.Join(root, "cache")

	for _, mount := range []string{
		filepath.Join(root, "alist"),
		filepath.Join(root, "nested", "cloud", "dav"),
	} {
		if _, err := os.Stat(mount); !os.IsNotExist(err) {
			t.Fatalf("测试前挂载点不应存在: %s", mount)
		}
		mt := &Mount{
			Key: "k", Name: "alist", Type: TypeRClone, Enable: true,
			MountPoint: mount,
			URL:        "https://10.0.0.1:8888/dav",
			Username:   "root", Password: "pw",
		}
		spec, err := m.rcloneSpecLocked("k", mt, "remote")
		if err != nil {
			t.Fatalf("rcloneSpecLocked(%s): %v", mount, err)
		}
		if st, err := os.Stat(mount); err != nil || !st.IsDir() {
			t.Fatalf("挂载点未创建为目录: %s (%v)", mount, err)
		}
		found := false
		for _, a := range spec.Args {
			if a == mount {
				found = true
			}
		}
		if !found {
			t.Fatalf("启动参数中缺少挂载点 %s: %v", mount, spec.Args)
		}
	}

	// 相对路径必须被拒绝，且不应在工作目录创建目录
	mt := &Mount{
		Key: "k", Name: "bad", Type: TypeRClone,
		MountPoint: filepath.Join("relative", "dir"),
		URL:        "https://10.0.0.1:8888/dav",
	}
	if _, err := m.rcloneSpecLocked("k", mt, "remote"); err == nil {
		t.Fatal("相对挂载点路径应被拒绝")
	}
}
