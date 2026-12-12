package main

import "testing"

func TestNormalizeVersion(t *testing.T) {
	cases := map[string]string{
		"v1.76.1":  "v1.76.1",
		"1.76.1":   "v1.76.1",
		" v2.0.0 ": "v2.0.0",
	}
	for in, want := range cases {
		got, err := normalizeVersion(in)
		if err != nil || got != want {
			t.Errorf("normalizeVersion(%q) = %q, %v，期望 %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "latest", "v1.76", "v1.76.1/evil"} {
		if _, err := normalizeVersion(in); err == nil {
			t.Errorf("normalizeVersion(%q) 应返回错误", in)
		}
	}
}

func TestTagFromURL(t *testing.T) {
	got, err := tagFromURL("https://github.com/rclone/rclone/releases/tag/v1.76.1")
	if err != nil || got != "v1.76.1" {
		t.Fatalf("tagFromURL = %q, %v", got, err)
	}
	if _, err := tagFromURL("https://github.com/rclone/rclone/releases/latest"); err == nil {
		t.Error("非 tag 地址应返回错误")
	}
}

func TestAssetNameUsesVersion(t *testing.T) {
	cases := []struct {
		version           string
		goos, goarch, arm string
		want              string
	}{
		{"v1.76.1", "linux", "amd64", "", "rclone-v1.76.1-linux-amd64.zip"},
		{"v1.76.1", "linux", "arm", "6", "rclone-v1.76.1-linux-arm-v6.zip"},
		{"v1.76.1", "darwin", "arm64", "", "rclone-v1.76.1-osx-arm64.zip"},
	}
	for _, c := range cases {
		got := assetName(c.version, c.goos, c.goarch, c.arm)
		if got != c.want {
			t.Errorf("assetName = %s，期望 %s", got, c.want)
		}
	}
}
