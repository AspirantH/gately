// embed-easytier 下载 EasyTier 官方发布包，抽取 easytier-core / easytier-cli
// （Windows 另外抽取 wintun.dll、Packet.dll、WinDivert64.sys），打成 tar.gz 写入
// internal/modules/easytier/embedded/easytier.tar.gz，供 Gately 通过 go:embed 内嵌。
//
// 用法：go run ./tools/embed-easytier [goos goarch [goarm]]
// 不传参数时使用当前运行环境；Makefile/CI 在交叉编译前调用本工具。
// 默认按 GitHub release 的 digest 校验；离线时设置 EASYTIER_LOCAL_ZIP 指向本地 zip，
// 可再用 EASYTIER_LOCAL_SHA256 指定期望摘要。官方没有发布该平台包时写入空占位文件。
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	repo    = "EasyTier/EasyTier"
	version = "v2.6.4"
)

type releaseAsset struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type releaseInfo struct {
	Assets []releaseAsset `json:"assets"`
}

type embedFile struct {
	name string
	mode int64
	data []byte
}

func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("找不到仓库根目录（go.mod）")
		}
		dir = parent
	}
}

// archName 与 internal/modules/easytier/install.go 中的映射保持一致：
// 两处都改版本号或新增平台时必须同步，否则在线安装和内嵌版本会指向不同发布包。
func archName(goos, goarch, goarm string) (string, error) {
	switch goos + "/" + goarch {
	case "linux/amd64":
		return "linux-x86_64", nil
	case "linux/arm64":
		return "linux-aarch64", nil
	case "linux/arm":
		switch goarm {
		case "5":
			return "linux-arm", nil
		case "6":
			return "linux-armhf", nil
		}
		return "linux-armv7", nil
	case "linux/mips":
		return "linux-mips", nil
	case "linux/mipsle":
		return "linux-mipsel", nil
	case "linux/riscv64":
		return "linux-riscv64", nil
	case "linux/loong64":
		return "linux-loongarch64", nil
	case "darwin/amd64":
		return "macos-x86_64", nil
	case "darwin/arm64":
		return "macos-aarch64", nil
	case "windows/amd64":
		return "windows-x86_64", nil
	case "windows/arm64":
		return "windows-arm64", nil
	case "windows/386":
		return "windows-i686", nil
	case "freebsd/amd64":
		return "freebsd-13.2-x86_64", nil
	}
	return "", fmt.Errorf("EasyTier 没有提供 %s/%s 的程序", goos, goarch)
}

func assetName(goos, goarch, goarm string) (string, error) {
	arch, err := archName(goos, goarch, goarm)
	if err != nil {
		return "", err
	}
	return "easytier-" + arch + "-" + version + ".zip", nil
}

func exeName(name, goos string) string {
	if goos == "windows" && filepath.Ext(name) == "" {
		return name + ".exe"
	}
	return name
}

func wantedFiles(goos string) []embedFile {
	files := []embedFile{
		{name: exeName("easytier-core", goos), mode: 0o755},
		{name: exeName("easytier-cli", goos), mode: 0o755},
	}
	if goos == "windows" {
		// Windows 版 easytier-core 依赖同目录的 DLL/驱动，缺一个都会启动失败。
		files = append(files,
			embedFile{name: "wintun.dll", mode: 0o644},
			embedFile{name: "Packet.dll", mode: 0o644},
			embedFile{name: "WinDivert64.sys", mode: 0o644},
		)
	}
	return files
}

func httpGet(client *http.Client, url string, ua string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载 %s 失败: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func assetDigest(rel *releaseInfo, name string) (string, error) {
	for _, a := range rel.Assets {
		if a.Name != name {
			continue
		}
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok || len(sum) != sha256.Size*2 {
			return "", fmt.Errorf("%s 缺少有效的 sha256 digest: %q", name, a.Digest)
		}
		return strings.ToLower(sum), nil
	}
	return "", fmt.Errorf("release 中找不到 %s", name)
}

func verifySum(data []byte, want string) error {
	h := sha256.Sum256(data)
	got := hex.EncodeToString(h[:])
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("校验失败: 期望 %s，实际 %s", want, got)
	}
	return nil
}

// extract 按基础文件名从 zip 中取需要的文件，忽略发布包里的目录层级。
func extract(data []byte, goos string) ([]embedFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	wanted := wantedFiles(goos)
	found := make(map[string][]byte, len(wanted))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(f.Name)
		keep := false
		for _, w := range wanted {
			if w.name == base {
				keep = true
				break
			}
		}
		if !keep {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		out, err := io.ReadAll(r)
		closeErr := r.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		found[base] = out
	}
	for i, w := range wanted {
		if len(found[w.name]) == 0 {
			return nil, fmt.Errorf("发布包中找不到 %s", w.name)
		}
		wanted[i].data = found[w.name]
	}
	return wanted, nil
}

// writeTarget 原子写入目标 tar.gz；files 为空时写 0 字节占位，表示当前构建未内嵌。
func writeTarget(root string, files []embedFile) (string, error) {
	outDir := filepath.Join(root, "internal", "modules", "easytier", "embedded")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(outDir, "easytier.tar.gz")
	if len(files) == 0 {
		if err := os.WriteFile(target, nil, 0o644); err != nil {
			return "", err
		}
		return target, nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, f := range files {
		h := &tar.Header{
			Name:     f.name,
			Mode:     f.mode,
			Size:     int64(len(f.data)),
			ModTime:  time.Unix(0, 0).UTC(),
			Typeflag: tar.TypeReg,
			Format:   tar.FormatPAX,
		}
		if err := tw.WriteHeader(h); err != nil {
			return "", err
		}
		if _, err := tw.Write(f.data); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}

	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return target, nil
}

func main() {
	goos, goarch, goarm := os.Getenv("GOOS"), os.Getenv("GOARCH"), os.Getenv("GOARM")
	if goos == "" {
		goos = runtimeGOOS()
	}
	if goarch == "" {
		goarch = runtimeGOARCH()
	}
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" {
		goos = args[0]
	}
	if len(args) > 1 && args[1] != "" {
		goarch = args[1]
	}
	if len(args) > 2 && args[2] != "" {
		goarm = args[2]
	}

	root, err := findRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	name, assetErr := assetName(goos, goarch, goarm)
	platform := strings.Trim(strings.Join([]string{goos, goarch, goarm}, "/"), "/")
	if assetErr != nil {
		target, writeErr := writeTarget(root, nil)
		if writeErr != nil {
			fmt.Fprintln(os.Stderr, writeErr)
			os.Exit(1)
		}
		fmt.Printf("EasyTier %s 没有官方发布包，跳过内嵌: %s（运行时回退在线安装）\n", platform, target)
		return
	}

	client := &http.Client{Timeout: 10 * time.Minute}
	var zipData []byte
	if local := strings.TrimSpace(os.Getenv("EASYTIER_LOCAL_ZIP")); local != "" {
		zipData, err = os.ReadFile(local)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取 EASYTIER_LOCAL_ZIP 失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("使用本地发布包 %s\n", local)
		if want := strings.TrimSpace(os.Getenv("EASYTIER_LOCAL_SHA256")); want != "" {
			if err := verifySum(zipData, want); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	} else {
		api := "https://api.github.com/repos/" + repo + "/releases/tags/" + version
		raw, err := httpGet(client, api, "gately-embed-easytier")
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取 release 信息失败: %v\n", err)
			os.Exit(1)
		}
		var rel releaseInfo
		if err := json.Unmarshal(raw, &rel); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		want, err := assetDigest(&rel, name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		url := "https://github.com/" + repo + "/releases/download/" + version + "/" + name
		zipData, err = httpGet(client, url, "gately-embed-easytier")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := verifySum(zipData, want); err != nil {
			fmt.Fprintf(os.Stderr, "%s %s\n", name, err)
			os.Exit(1)
		}
	}

	files, err := extract(zipData, goos)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解压 EasyTier 失败: %v\n", err)
		os.Exit(1)
	}
	target, err := writeTarget(root, files)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	st, _ := os.Stat(target)
	fmt.Printf("已内嵌 EasyTier: %s (%s, %d 字节)\n", target, platform, st.Size())
}

func runtimeGOOS() string {
	return runtime.GOOS
}

func runtimeGOARCH() string {
	return runtime.GOARCH
}
