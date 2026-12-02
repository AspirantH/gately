package storage

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/wangwanjie/gately/internal/binstall"
)

// rcloneReleaseRepo 是 rclone 的 GitHub 仓库。
const rcloneReleaseRepo = "rclone/rclone"

// rcloneArchName 返回 rclone 发布包中平台 p 的名称。
// 官方资产用连字符分隔系统与架构（linux-amd64），macOS 称作 osx，ARMv6/v7 单独区分。
func rcloneArchName(p binstall.Platform) (string, error) {
	switch p.OS + "/" + p.Arch {
	case "linux/386", "linux/amd64", "linux/arm64", "linux/mips", "linux/mipsle",
		"linux/mips64", "linux/mips64le", "linux/ppc64le", "linux/s390x",
		"linux/riscv64", "linux/loong64",
		"windows/386", "windows/amd64", "windows/arm64",
		"freebsd/386", "freebsd/amd64", "freebsd/arm", "freebsd/arm64",
		"netbsd/386", "netbsd/amd64", "netbsd/arm", "netbsd/arm64",
		"openbsd/386", "openbsd/amd64", "openbsd/arm", "openbsd/arm64",
		"solaris/amd64":
		return p.OS + "-" + p.Arch, nil
	case "darwin/amd64", "darwin/arm64":
		return "osx-" + p.Arch, nil
	case "linux/arm":
		switch p.ARM {
		case "7":
			return "linux-arm-v7", nil
		case "6":
			return "linux-arm-v6", nil
		default:
			return "linux-arm", nil
		}
	}
	return "", binstall.Unsupported("rclone 没有提供 %s 的程序", p)
}

// rcloneAssetName 返回版本 ver（含 v）在平台 p 上的发布包名。
func rcloneAssetName(ver string, p binstall.Platform) (string, error) {
	arch, err := rcloneArchName(p)
	if err != nil {
		return "", err
	}
	return "rclone-" + ver + "-" + arch + ".zip", nil
}

var rcloneVersionRe = regexp.MustCompile(`(?m)^rclone\s+v?(\d+\.\d+\.\d+\S*)`)

// rcloneInstallSpec 描述 rclone 的在线安装：发布包是 zip，内含 rclone 可执行文件。
func rcloneInstallSpec() binstall.Spec {
	return binstall.Spec{
		Key:   "rclone",
		Name:  "rclone",
		Files: []string{"rclone"},
		Check: func(p binstall.Platform) error {
			_, err := rcloneArchName(p)
			return err
		},
		Resolve: func(ctx context.Context, client *http.Client, p binstall.Platform, version string) (*binstall.Release, error) {
			if _, err := rcloneArchName(p); err != nil {
				return nil, err
			}
			rel, err := binstall.FetchGitHubRelease(ctx, client, rcloneReleaseRepo, version)
			if err != nil {
				return nil, err
			}
			ver := strings.TrimSpace(rel.TagName)
			name, err := rcloneAssetName(ver, p)
			if err != nil {
				return nil, err
			}
			return binstall.GitHubAssetRelease(ctx, client, rel, ver, name, "SHA256SUMS")
		},
		Probe: func(path string) (string, error) {
			v, err := binstall.ProbeOutput(path, rcloneVersionRe, "version")
			if err != nil {
				return "", err
			}
			return "v" + v, nil
		},
	}
}
