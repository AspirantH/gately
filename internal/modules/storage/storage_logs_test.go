package storage

import (
	"fmt"
	"testing"

	"github.com/wangwanjie/gately/internal/module"
)

// 来源下拉应列出全部挂载点，包括尚未产生日志的，格式与写入时一致。
func TestStorageLogSources(t *testing.T) {
	m := newRCloneTestModule(t)
	m.cfg.Mounts = []Mount{
		{Name: "本机", Type: TypeLocal},
		{Name: "alist", Type: TypeRClone},
	}
	got := m.LogSources()
	want := []string{"挂载", "挂载/本机", "挂载/alist"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("LogSources = %q, want %q", got, want)
	}
	var _ module.LogSourcer = m
}

func TestStorageLogSource(t *testing.T) {
	if got := storageLogSource(""); got != "挂载" {
		t.Fatalf("empty source = %q", got)
	}
	if got := storageLogSource("alist"); got != "挂载/alist" {
		t.Fatalf("source = %q", got)
	}
}
