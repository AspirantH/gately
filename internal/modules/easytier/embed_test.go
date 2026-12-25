package easytier

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/wangwanjie/gately/internal/binstall"
)

func fakePayload(tag byte) []byte {
	// 前 4 字节是 ELF 魔数，后面用不可压缩的伪随机数据把包撑过内嵌阈值。
	data := make([]byte, embeddedEasyTierMinSize+4096)
	copy(data, []byte{0x7f, 'E', 'L', 'F'})
	var x uint32 = 0x12345678
	for i := 4; i < len(data); i++ {
		x = x*1664525 + 1013904223
		data[i] = byte(x>>24) ^ tag
	}
	return data
}

func testEmbedArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	files := []struct {
		name string
		mode int64
		data []byte
	}{
		{binstall.ExeName(coreName), 0o755, fakePayload(1)},
		{binstall.ExeName(cliName), 0o755, fakePayload(2)},
		{"wintun.dll", 0o644, []byte{'M', 'Z', 0x90, 0x00, 'd', 'l', 'l'}},
	}
	for _, f := range files {
		h := &tar.Header{
			Name: f.name, Mode: f.mode, Size: int64(len(f.data)),
			Typeflag: tar.TypeReg, Format: tar.FormatPAX, ModTime: time.Unix(0, 0).UTC(),
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractEmbeddedEasyTier(t *testing.T) {
	data := testEmbedArchive(t)
	dir := t.TempDir()
	core, cli, err := extractEmbeddedEasyTier(data, dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(core) != binstall.ExeName(coreName) || filepath.Base(cli) != binstall.ExeName(cliName) {
		t.Fatalf("解压路径不符合预期: %s, %s", core, cli)
	}
	for _, path := range []string{core, cli, filepath.Join(dir, "wintun.dll")} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() == 0 {
			t.Errorf("%s 应非空", path)
		}
		if (path == core || path == cli) && runtime.GOOS != "windows" && st.Mode().Perm()&0o100 == 0 {
			t.Errorf("%s 应可执行: %v", path, st.Mode())
		}
	}

	// 用户已有可用程序时不能被内嵌版覆盖。
	want := append([]byte{0x7f, 'E', 'L', 'F'}, []byte("user-core")...)
	if err := os.WriteFile(core, want, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := extractEmbeddedEasyTier(data, dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(core)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("已有程序被内嵌版覆盖")
	}
}

func disableEmbeddedEasyTier(t *testing.T) {
	t.Helper()
	saved := embeddedEasyTierTGZ
	embeddedEasyTierTGZ = nil
	t.Cleanup(func() { embeddedEasyTierTGZ = saved })
}

func useEmbeddedEasyTier(t *testing.T, data []byte) {
	t.Helper()
	saved := embeddedEasyTierTGZ
	embeddedEasyTierTGZ = data
	t.Cleanup(func() { embeddedEasyTierTGZ = saved })
}

func TestExtractEmbeddedEasyTierPreserving(t *testing.T) {
	data := testEmbedArchive(t)
	dir := t.TempDir()
	core := filepath.Join(dir, binstall.ExeName(coreName))
	fake := []byte("#!/bin/sh\nexit 0\n")
	if err := os.WriteFile(core, fake, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := extractEmbeddedEasyTierPreserving(data, dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(core)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, fake) {
		t.Error("启动时不应覆盖已有非空文件")
	}
	cli := filepath.Join(dir, binstall.ExeName(cliName))
	if st, err := os.Stat(cli); err != nil || st.Size() == 0 {
		t.Fatalf("缺失的 cli 应被补齐: %v", err)
	}
}

func TestExtractEmbeddedEasyTierPlaceholder(t *testing.T) {
	if _, _, err := extractEmbeddedEasyTier([]byte("placeholder"), t.TempDir()); err == nil {
		t.Error("空占位应返回未内嵌错误")
	}
}
