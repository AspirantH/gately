package easytier

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/wangwanjie/gately/internal/binstall"
)

//go:embed embedded/easytier.tar.gz
var embeddedEasyTierTGZ []byte

// 构建脚本未运行时仓库里保留的是空占位文件，低于该阈值视为“当前构建未内嵌”。
const embeddedEasyTierMinSize = 1 << 20

type embeddedResult struct {
	core string
	cli  string
}

var embeddedCache = struct {
	sync.Mutex
	byDir map[string]embeddedResult
}{byDir: map[string]embeddedResult{}}

// embeddedEasyTierPaths 把内嵌的 EasyTier 程序固化解压到配置目录 bin。
// 与在线安装器、resolveCore/resolveCLI 共用同一路径：已存在且像可执行文件的版本不覆盖，
// 避免把用户上传或在线安装的版本还原成内嵌版。
func (m *Module) embeddedEasyTierPaths() (string, string, error) {
	binDir := filepath.Join(m.store.Dir(), "bin")
	embeddedCache.Lock()
	r, ok := embeddedCache.byDir[binDir]
	embeddedCache.Unlock()
	if ok {
		return r.core, r.cli, nil
	}
	core, cli, err := extractEmbeddedEasyTier(embeddedEasyTierTGZ, binDir)
	if err != nil {
		return "", "", err
	}
	embeddedCache.Lock()
	embeddedCache.byDir[binDir] = embeddedResult{core: core, cli: cli}
	embeddedCache.Unlock()
	return core, cli, nil
}

// ensureEmbeddedEasyTierOnStart 在 Gately 启动时把内嵌程序补齐到配置目录 bin，
// 让安装页立即显示已安装，首次使用也不必等实例启动才释放。已有非空文件一律保留，
// 避免覆盖用户上传或在线安装的版本。
func (m *Module) ensureEmbeddedEasyTierOnStart() {
	binDir := filepath.Join(m.store.Dir(), "bin")
	if nonEmptyRegular(filepath.Join(binDir, binstall.ExeName(coreName))) &&
		nonEmptyRegular(filepath.Join(binDir, binstall.ExeName(cliName))) {
		return
	}
	if len(embeddedEasyTierTGZ) < embeddedEasyTierMinSize {
		return
	}
	if _, _, err := extractEmbeddedEasyTierPreserving(embeddedEasyTierTGZ, binDir); err != nil {
		m.moduleLog().Warnf("解压内置 EasyTier 失败: %v", err)
	}
}

// extractEmbeddedEasyTier 从 tar.gz 中解压 core/cli；拆成独立函数便于用合成包测试。
// 原有的“损坏残留也替换”语义保持不变，供进程启动时使用。
func extractEmbeddedEasyTier(data []byte, binDir string) (string, string, error) {
	return extractEmbeddedEasyTierWithPolicy(data, binDir, false)
}

// extractEmbeddedEasyTierPreserving 只补齐缺失文件，已有非空文件不覆盖，供启动时使用。
func extractEmbeddedEasyTierPreserving(data []byte, binDir string) (string, string, error) {
	return extractEmbeddedEasyTierWithPolicy(data, binDir, true)
}

func extractEmbeddedEasyTierWithPolicy(data []byte, binDir string, preserveExisting bool) (string, string, error) {
	if len(data) < embeddedEasyTierMinSize {
		return "", "", errors.New("当前构建未内嵌 easytier")
	}
	coreNameOnDisk, cliNameOnDisk := binstall.ExeName(coreName), binstall.ExeName(cliName)
	corePath, cliPath := filepath.Join(binDir, coreNameOnDisk), filepath.Join(binDir, cliNameOnDisk)
	coreOK, cliOK := keepEmbeddedFile(corePath, preserveExisting), keepEmbeddedFile(cliPath, preserveExisting)

	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", "", fmt.Errorf("解压内置 EasyTier 失败: %w", err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	wanted := map[string]string{coreNameOnDisk: "core", cliNameOnDisk: "cli"}
	// Windows 版 core 依赖同目录的 DLL/驱动，内嵌包里一并带上；Linux/OpenWrt 不含这些文件。
	for _, extra := range []string{"wintun.dll", "Packet.dll", "WinDivert64.sys"} {
		wanted[extra] = "extra"
	}
	type item struct {
		name string
		role string
		mode os.FileMode
		data []byte
	}
	var items []item
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", fmt.Errorf("解压内置 EasyTier 失败: %w", err)
		}
		// 只接受白名单基础名，避免内嵌包里出现越界路径。
		role, ok := wanted[filepath.Base(h.Name)]
		if !ok || h.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			return "", "", fmt.Errorf("解压内置 EasyTier 失败: %w", err)
		}
		mode := os.FileMode(h.Mode & 0o777)
		if mode == 0 {
			mode = 0o755
		}
		items = append(items, item{name: filepath.Base(h.Name), role: role, mode: mode, data: body})
	}
	got := map[string]bool{}
	for _, it := range items {
		got[it.role] = true
	}
	if !got["core"] || !got["cli"] {
		return "", "", errors.New("内置 EasyTier 包缺少程序")
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", "", err
	}
	for _, it := range items {
		keep := false
		switch it.role {
		case "core":
			keep = coreOK
		case "cli":
			keep = cliOK
		default:
			keep = keepEmbeddedFile(filepath.Join(binDir, it.name), preserveExisting)
		}
		if keep {
			continue
		}
		if err := writeEmbeddedFile(filepath.Join(binDir, it.name), it.data, it.mode); err != nil {
			return "", "", err
		}
	}
	return corePath, cliPath, nil
}

func writeEmbeddedFile(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := f.Write(data)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	// Windows 不允许 Rename 覆盖已存在文件；覆盖损坏的残留文件前先移除。
	_ = os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// keepEmbeddedFile 判断已有文件是否应保留。启动时只认非空普通文件，
// 避免把用户程序或测试替身覆盖掉；进程启动时仍要求是可执行格式，防止损坏残留导致难以理解的错误。
func keepEmbeddedFile(path string, preserveExisting bool) bool {
	if !nonEmptyRegular(path) {
		return false
	}
	return preserveExisting || validExecutableAt(path)
}

func nonEmptyRegular(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func validExecutableAt(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	head := make([]byte, 4)
	_, err = io.ReadFull(f, head)
	_ = f.Close()
	return err == nil && easytierExecutable(head)
}

// easytierExecutable 只做基础的可执行格式校验，避免把网页等文本文件当成程序保存。
func easytierExecutable(head []byte) bool {
	if len(head) < 4 {
		return false
	}
	return (head[0] == 0x7f && head[1] == 'E' && head[2] == 'L' && head[3] == 'F') ||
		(head[0] == 'M' && head[1] == 'Z') ||
		(head[0] == 0xfe && head[1] == 0xed) ||
		(head[0] == 0xce && head[1] == 0xfa)
}
