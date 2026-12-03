package storage

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wangwanjie/gately/internal/binstall"
)

// winFspRepo 是 WinFsp 的 GitHub 仓库，复用全局 GitHub Token 与更新代理。
const winFspRepo = "winfsp/winfsp"

var winFspAssetRe = regexp.MustCompile(`(?i)^winfsp-([0-9][0-9a-z.\-]*)\.msi$`)

// winFspVersion 从 winfsp-2.2.26323.msi 这样的资产名提取可直接与注册表比较的版本。
func winFspVersion(asset string) string {
	if m := winFspAssetRe.FindStringSubmatch(asset); m != nil {
		return m[1]
	}
	return ""
}

// resolveWinFspRelease 查询官方 release，取 msi 资产与 release 正文公布的 SHA-256。
func resolveWinFspRelease(ctx context.Context, client *http.Client, p binstall.Platform, version string) (*binstall.Release, error) {
	if p.OS != "windows" {
		return nil, binstall.Unsupported("WinFsp 仅适用于 Windows")
	}
	rel, err := binstall.FetchGitHubRelease(ctx, client, winFspRepo, version)
	if err != nil {
		return nil, err
	}
	var asset *binstall.GitHubAsset
	for i := range rel.Assets {
		if strings.HasPrefix(strings.ToLower(rel.Assets[i].Name), "winfsp-") && strings.HasSuffix(strings.ToLower(rel.Assets[i].Name), ".msi") {
			asset = &rel.Assets[i]
			break
		}
	}
	if asset == nil {
		return nil, fmt.Errorf("版本 %s 没有找到 WinFsp 安装包", rel.TagName)
	}
	ver := winFspVersion(asset.Name)
	if ver == "" {
		ver = rel.TagName
	}
	return &binstall.Release{
		Version: ver,
		Asset: binstall.Asset{
			Name:   asset.Name,
			URL:    asset.URL,
			Size:   asset.Size,
			SHA256: binstall.FindChecksum(rel.Body, asset.Name),
		},
	}, nil
}

// newWinFspInstaller 创建 WinFsp 系统组件安装器。下载与 SHA-256 校验复用 binstall，
// 校验通过后才执行 msiexec；安装成功后重新拉起依赖 WinFsp 的 rclone 挂载。
func (m *Module) newWinFspInstaller() *binstall.Installer {
	return binstall.New(binstall.Spec{
		Key:     "winfsp",
		Name:    "WinFsp",
		Resolve: resolveWinFspRelease,
		Check: func(p binstall.Platform) error {
			if p.OS != "windows" {
				return binstall.Unsupported("WinFsp 仅适用于 Windows")
			}
			return nil
		},
		System: &binstall.SystemSpec{
			Check:     winFspCheck,
			Installed: winFspStatus,
			Install:   installWinFsp,
			Uninstall: uninstallWinFsp,
		},
	}, binstall.Options{
		// 仅作为下载暂存目录；系统组件本身安装到 Program Files，由 Installed().Path 给出
		BinDir: filepath.Join(m.store.Dir(), "bin"),
		Logs:   m.logs,
		Client: func() *http.Client { return m.httpClient() },
		GetProxy: func() string {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.cfg.Install.Proxy
		},
		SetProxy: func(proxy string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			old := m.cfg.Install.Proxy
			m.cfg.Install.Proxy = proxy
			if err := m.store.Save(ID, m.cfg); err != nil {
				m.cfg.Install.Proxy = old
				return err
			}
			return nil
		},
		OnChange: func() {
			m.mu.Lock()
			keys := make([]string, 0)
			for _, mt := range m.cfg.Mounts {
				if mt.Type == TypeRClone && mt.Enable {
					keys = append(keys, mt.Key)
				}
			}
			m.mu.Unlock()
			for _, k := range keys {
				m.syncRClone(k)
			}
		},
	})
}
