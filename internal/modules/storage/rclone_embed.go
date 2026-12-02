package storage

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

//go:embed embedded/rclone.gz
var embeddedRCloneGZ []byte

// 构建脚本未运行时仓库里保留的是空占位文件，低于该阈值视为“当前构建未内嵌”。
const embeddedRCloneMinSize = 1 << 20

// embeddedRClonePath 把内嵌的精简 rclone 解压到配置目录 bin/.embedded/<摘要>/，
// 与在线安装器管理的 bin/rclone 分开，避免覆盖或混淆用户下载的版本。
func (m *Module) embeddedRClonePath() (string, error) {
	if len(embeddedRCloneGZ) < embeddedRCloneMinSize {
		return "", errors.New("当前构建未内嵌 rclone")
	}
	sum := sha256.Sum256(embeddedRCloneGZ)
	dir := filepath.Join(m.store.Dir(), "bin", ".embedded", hex.EncodeToString(sum[:8]))
	name := "rclone"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(embeddedRCloneGZ))
	if err != nil {
		return "", fmt.Errorf("解压内置 rclone 失败: %w", err)
	}
	defer gz.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, gz)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(tmp)
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}
