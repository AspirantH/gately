// embed-rclone 下载官方完整版 rclone，gzip 压缩后写入
// internal/modules/storage/embedded/rclone.gz，供 Gately 通过 go:embed 内嵌。
// 用法：go run ./tools/embed-rclone [goos goarch [goarm]]
// 不传参数时使用当前运行环境；Makefile/CI 在交叉编译前调用本工具。
// 默认从 GitHub 下载官方 zip 并核对 SHA256SUMS；离线时设置 RCLONE_LOCAL_ZIP 指向本地 zip。
// rclone 官方没有发布该平台的包时（例如 linux/riscv64），写入 0 字节占位文件并跳过，
// Gately 仍可编译，运行时查找外部 rclone。
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	repo    = "rclone/rclone"
	version = "v1.76.0"
)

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

func assetName(goos, goarch, goarm string) string {
	arch := func() string {
		key := goos + "/" + goarch
		switch key {
		case "darwin/amd64", "darwin/arm64":
			return "osx-" + goarch
		case "linux/arm":
			if goarm == "6" {
				return "linux-arm-v6"
			}
			return "linux-arm-v7"
		default:
			return goos + "-" + goarch
		}
	}()
	return "rclone-" + version + "-" + arch + ".zip"
}

func httpGet(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载 %s 失败: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func sumHasAsset(sums []byte, name string) bool {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == name {
			return true
		}
	}
	return false
}

func verifySum(sums []byte, name string, data []byte) error {
	h := sha256.Sum256(data)
	got := hex.EncodeToString(h[:])
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == name {
			if !strings.EqualFold(fields[0], got) {
				return fmt.Errorf("%s 校验失败: 期望 %s，实际 %s", name, fields[0], got)
			}
			return nil
		}
	}
	return fmt.Errorf("SHA256SUMS 中找不到 %s", name)
}

// extract 从 zip 中取出 rclone 可执行文件（忽略目录层级）。
func extract(data []byte, goos string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	want := "rclone"
	if goos == "windows" {
		want += ".exe"
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || filepath.Base(f.Name) != want {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		out, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		return out, nil
	}
	return nil, fmt.Errorf("发布包中找不到 %s", want)
}

// writeTarget 原子写入目标文件。bin 为空时写 0 字节占位。
func writeTarget(root string, bin []byte) (string, error) {
	outDir := filepath.Join(root, "internal", "modules", "storage", "embedded")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(outDir, "rclone.gz")
	if len(bin) == 0 {
		if err := os.WriteFile(target, nil, 0o644); err != nil {
			return "", err
		}
		return target, nil
	}
	tmp := target + ".tmp"
	gz, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	zw := gzip.NewWriter(gz)
	_, err = zw.Write(bin)
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := gz.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return target, nil
}

func main() {
	goos, goarch, goarm := runtime.GOOS, runtime.GOARCH, ""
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
	name := assetName(goos, goarch, goarm)
	platform := strings.Join([]string{goos, goarch, goarm}, "/")

	var zipData []byte
	if local := strings.TrimSpace(os.Getenv("RCLONE_LOCAL_ZIP")); local != "" {
		zipData, err = os.ReadFile(local)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取 RCLONE_LOCAL_ZIP 失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("使用本地发布包 %s\n", local)
	} else {
		client := &http.Client{Timeout: 10 * time.Minute}
		base := "https://github.com/" + repo + "/releases/download/" + version + "/"
		sums, err := httpGet(client, base+"SHA256SUMS")
		if err != nil {
			fmt.Fprintf(os.Stderr, "下载 SHA256SUMS 失败: %v\n", err)
			os.Exit(1)
		}
		if !sumHasAsset(sums, name) {
			// rclone 官方未发布该平台：写入占位文件，让 Gately 编译通过，运行时用外部 rclone
			target, writeErr := writeTarget(root, nil)
			if writeErr != nil {
				fmt.Fprintln(os.Stderr, writeErr)
				os.Exit(1)
			}
			fmt.Printf("rclone %s 没有官方发布包，跳过内嵌: %s（运行时使用外部 rclone）\n", platform, target)
			return
		}
		zipData, err = httpGet(client, base+name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "下载 rclone 失败: %v\n", err)
			os.Exit(1)
		}
		if err := verifySum(sums, name, zipData); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	bin, err := extract(zipData, goos)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解压 rclone 失败: %v\n", err)
		os.Exit(1)
	}
	target, err := writeTarget(root, bin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	st, _ := os.Stat(target)
	fmt.Printf("已内嵌完整版 rclone: %s (%s, %d 字节)\n", target, platform, st.Size())
}
