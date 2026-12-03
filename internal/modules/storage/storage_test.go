package storage

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wangwanjie/gately/internal/config"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
)

// exercise 对任意后端执行完整的增删改查流程。
func exercise(t *testing.T, b backend) {
	t.Helper()
	if err := b.Mkdir("/docs"); err != nil {
		t.Fatal("mkdir:", err)
	}
	body := "hello"
	if err := b.Put("/docs/a.txt", strings.NewReader(body), int64(len(body))); err != nil {
		t.Fatal("put:", err)
	}
	es, err := b.List("/")
	if err != nil || len(es) != 1 || es[0].Name != "docs" || !es[0].IsDir {
		t.Fatalf("根目录列表不正确: %v %+v", err, es)
	}
	es, err = b.List("/docs")
	if err != nil || len(es) != 1 || es[0].Name != "a.txt" || es[0].IsDir || es[0].Size != 5 {
		t.Fatalf("子目录列表不正确: %v %+v", err, es)
	}
	rc, size, _, err := b.Open("/docs/a.txt")
	if err != nil {
		t.Fatal("open:", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != body || size != 5 {
		t.Fatalf("内容不一致: %q %d", got, size)
	}
	if err := b.Rename("/docs/a.txt", "/docs/b.txt"); err != nil {
		t.Fatal("rename:", err)
	}
	if _, _, _, err := b.Open("/docs/a.txt"); err != errNotFound {
		t.Fatalf("旧文件应不存在: %v", err)
	}
	if err := b.Remove("/docs"); err != nil {
		t.Fatal("remove:", err)
	}
	if es, _ := b.List("/"); len(es) != 0 {
		t.Fatalf("删除后应为空: %+v", es)
	}
	if err := b.Remove("/"); err == nil {
		t.Fatal("删除根目录应被拒绝")
	}
}

func TestLocalBackend(t *testing.T) {
	root := t.TempDir()
	b, err := newLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	exercise(t, b)

	// 路径穿越与符号链接都不能越出根目录
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o644)
	if _, _, _, err := b.Open("/../../" + filepath.Base(outside) + "/secret"); err == nil {
		t.Fatal("路径穿越应失败")
	}
	_ = os.Symlink(outside, filepath.Join(root, "link"))
	if _, _, _, err := b.Open("/link/secret"); err == nil {
		t.Fatal("符号链接越界应失败")
	}
}

func TestMountValidate(t *testing.T) {
	m := Mount{Name: "x", Type: TypeLocal, Path: "relative"}
	if err := m.Validate(); err == nil {
		t.Fatal("相对路径应报错")
	}
	m = Mount{Name: "x", Type: TypeLocal, Path: t.TempDir()}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	m = Mount{Name: "x", Type: legacyTypeWebDAV, URL: "ftp://h"}
	if err := m.Validate(); err == nil {
		t.Fatal("非 http 地址应报错")
	}
	if m.Type != TypeRClone {
		t.Fatalf("旧 webdav 类型应归一化为 rclone，实际为 %q", m.Type)
	}
	m = Mount{Name: "x", Type: legacyTypeWebDAV, URL: "https://dav.example.com/dav"}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if m.Type != TypeRClone || m.MountPoint == "" {
		t.Fatalf("旧 webdav 类型应迁移为带挂载点的 rclone: %+v", m)
	}
}

func TestMigrateLegacyWebDAVOnLoad(t *testing.T) {
	st, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"mounts":[{"key":"k1","name":"旧 WebDAV","type":"webdav","enable":true,"url":"https://dav.example.com/dav","username":"u","password":"p"}]}`
	if err := st.WriteRaw(ID, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logbuf.New(20, log.New(io.Discard, "", 0))}); err != nil {
		t.Fatal(err)
	}
	mt := m.coll.Find("k1")
	if mt == nil || mt.Type != TypeRClone || mt.MountPoint == "" || !mt.Enable {
		t.Fatalf("旧 WebDAV 配置未迁移为启用的 rclone: %+v", mt)
	}
	t.Cleanup(func() { _ = os.RemoveAll(mt.MountPoint) })

	// MountList 是备份模块看到的导出视图，迁移后也应只暴露 rclone 类型
	list := m.MountList()
	if len(list) != 1 || list[0].Key != "k1" || list[0].Type != TypeRClone || !list[0].Enable {
		t.Fatalf("导出视图未反映迁移结果: %+v", list)
	}

	var saved fileConfig
	if _, err := st.Load(ID, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Mounts) != 1 || saved.Mounts[0].Type != TypeRClone || saved.Mounts[0].MountPoint != mt.MountPoint {
		t.Fatalf("迁移结果未落盘: %+v", saved.Mounts)
	}
}
