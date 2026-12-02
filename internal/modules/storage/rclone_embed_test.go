package storage

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/wangwanjie/gately/internal/config"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
)

func newRCloneTestModule(t *testing.T) *Module {
	t.Helper()
	dir := t.TempDir()
	st, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logbuf.New(20, log.New(io.Discard, "", 0))}); err != nil {
		t.Fatal(err)
	}
	return m
}

// 内嵌 rclone 固化到 bin/rclone，已存在的用户版本不应被覆盖。
func TestEmbeddedRClonePathFixedLocation(t *testing.T) {
	m := newRCloneTestModule(t)
	name := "rclone"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binDir := filepath.Join(m.store.Dir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(binDir, name)
	// 模拟真实的用户二进制：带 ELF 头，确保格式校验通过后仍不覆盖
	marker := append([]byte{0x7f, 'E', 'L', 'F', 0, 0, 0, 0}, []byte("user-supplied binary")...)
	if err := os.WriteFile(path, marker, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := m.embeddedRClonePath()
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("内嵌 rclone 路径 = %q, want %q", got, path)
	}
	data, err := os.ReadFile(got)
	if err != nil || string(data) != string(marker) {
		t.Fatalf("不应覆盖已有的 bin/rclone: %s %v", got, err)
	}
}
