package storage

import (
	"bytes"
	"compress/gzip"
	_ "embed"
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

// embeddedRClonePath 把内嵌的精简 rclone 固化解压到配置目录 bin/rclone（Windows 为 rclone.exe）。
//
// 与在线安装器、上传接口共用同一路径：如果 bin/rclone 已存在（用户上传或在线安装的版本），
// 直接复用而不覆盖，避免反复把用户版本还原成内嵌版。历史 bin/.embedded/<摘要>/ 目录
// 在首次解压时清理一次，避免升级后留下无用副本。
func (m *Module) embeddedRClonePath() (string, error) {
	binDir := filepath.Join(m.store.Dir(), "bin")
	name := "rclone"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(binDir, name)
	if st, err := os.Stat(path); err == nil && st.Size() > 0 && !st.IsDir() {
		// 仅凭文件大小不足以判断可用：残留的损坏文件会让 rclone 启动时报难以理解的错误。
		if f, err := os.Open(path); err == nil {
			head := make([]byte, 4)
			_, readErr := io.ReadFull(f, head)
			_ = f.Close()
			if readErr == nil && rcloneExecutable(head) {
				return path, nil
			}
		}
	}
	if len(embeddedRCloneGZ) < embeddedRCloneMinSize {
		return "", errors.New("当前构建未内嵌 rclone")
	}
	// 清理旧版内嵌缓存（新版本已固化到 bin/rclone）
	_ = os.RemoveAll(filepath.Join(binDir, ".embedded"))
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	gz, err := gzip.NewReader(bytes.NewReader(embeddedRCloneGZ))
	if err != nil {
		return "", fmt.Errorf("解压内置 rclone 失败: %w", err)
	}
	defer gz.Close()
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
	// Windows 不允许 Rename 覆盖已存在文件；覆盖损坏的残留文件前先移除
	_ = os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}
