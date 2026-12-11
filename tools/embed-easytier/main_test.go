package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestArchName(t *testing.T) {
	cases := []struct {
		goos, goarch, goarm, want string
	}{
		{"linux", "amd64", "", "linux-x86_64"},
		{"linux", "arm64", "", "linux-aarch64"},
		{"linux", "arm", "6", "linux-armhf"},
		{"linux", "arm", "", "linux-armv7"},
		{"linux", "mipsle", "", "linux-mipsel"},
		{"windows", "amd64", "", "windows-x86_64"},
	}
	for _, c := range cases {
		got, err := archName(c.goos, c.goarch, c.goarm)
		if err != nil || got != c.want {
			t.Errorf("archName(%s,%s,%s) = %q,%v，期望 %q", c.goos, c.goarch, c.goarm, got, err, c.want)
		}
	}
	if _, err := archName("plan9", "amd64", ""); err == nil {
		t.Error("未支持平台应返回错误")
	}
}

func TestExtract(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string]string{
		"easytier-x86_64/easytier-core": "core",
		"easytier-x86_64/easytier-cli":  "cli",
		"easytier-x86_64/readme.txt":    "ignored",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := extract(buf.Bytes(), "linux")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || string(files[0].data) != "core" || string(files[1].data) != "cli" {
		t.Errorf("extract 结果不符合预期: %+v", files)
	}
}

func TestWriteTarget(t *testing.T) {
	root := t.TempDir()
	files := []embedFile{
		{name: "b.txt", mode: 0o644, data: []byte("second")},
		{name: "a.bin", mode: 0o755, data: []byte("first")},
	}
	first, err := writeTarget(root, files)
	if err != nil {
		t.Fatal(err)
	}
	one, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	second, err := writeTarget(root, files)
	if err != nil {
		t.Fatal(err)
	}
	two, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(one, two) {
		t.Error("同样的输入应产生同样的内嵌包")
	}
	if first != filepath.Join(root, "internal", "modules", "easytier", "embedded", "easytier.tar.gz") {
		t.Errorf("输出路径不符合预期: %s", first)
	}

	empty, err := writeTarget(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(empty)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Errorf("占位文件应为空，实际 %d 字节", st.Size())
	}
}
