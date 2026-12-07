package storage

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/wangwanjie/gately/internal/crud"
	"github.com/wangwanjie/gately/internal/luckyimport"
)

// ImportLucky 实现 luckyimport.Importer，迁移 Lucky 存储管理中的本地/WebDAV 存储，
// 以及 lucky_rclone.lkcf 中的 rclone WebDAV 远程挂载。
// 沿用 Lucky 的存储 Key，FTP / WebDAV 用户引用的存储在之后单独导入时仍能解析。
func (m *Module) ImportLucky(doc luckyimport.Document, opts luckyimport.Options) (*luckyimport.Report, error) {
	var rep *luckyimport.Report
	var mounts []Mount
	add := func(items []luckyimport.StorageItem) {
		for _, it := range items {
			mt, warns, skip := convertLuckyStore(it, opts)
			rep.Warnings = append(rep.Warnings, warns...)
			if skip != "" {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s: 跳过，%s", it.Remark, skip))
				continue
			}
			if err := validate(&mt); err != nil {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s: 跳过，%v", it.Remark, err))
				continue
			}
			mounts = append(mounts, mt)
		}
	}
	if items, ok, err := luckyimport.StorageList(doc); ok {
		if err != nil {
			return nil, err
		}
		rep = &luckyimport.Report{Module: ID, Title: m.Title(), Found: len(items)}
		add(items)
	}
	if items, ok, err := luckyimport.RCloneList(doc); ok {
		if err != nil {
			return nil, err
		}
		if rep == nil {
			rep = &luckyimport.Report{Module: ID, Title: m.Title()}
		}
		rep.Found += len(items)
		for _, it := range items {
			mt, warns, skip := convertLuckyRClone(it, opts)
			rep.Warnings = append(rep.Warnings, warns...)
			if skip != "" {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s: 跳过，%s", it.Remark, skip))
				continue
			}
			if err := validate(&mt); err != nil {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s: 跳过，%v", it.Remark, err))
				continue
			}
			mounts = append(mounts, mt)
		}
	}
	if rep == nil {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	names, keys := map[string]bool{}, map[string]bool{}
	for _, mt := range m.cfg.Mounts {
		names[mt.Name], keys[mt.Key] = true, true
	}
	var fresh []Mount
	for _, mt := range mounts {
		if names[mt.Name] {
			rep.Warnings = append(rep.Warnings, luckyimport.Skipped(mt.Name))
			continue
		}
		if mt.Key == "" || keys[mt.Key] {
			mt.Key = crud.NewKey()
		}
		names[mt.Name], keys[mt.Key] = true, true
		fresh = append(fresh, mt)
	}
	rep.Imported = len(fresh)
	if opts.DryRun {
		return rep, nil
	}
	old := m.cfg.Mounts
	m.cfg.Mounts = append(append([]Mount(nil), old...), fresh...)
	if err := m.saveConfig(); err != nil {
		m.cfg.Mounts = old
		return nil, err
	}
	return rep, nil
}

// convertLuckyStore 转换一项存储，skip 非空时表示无法迁移及原因。
func convertLuckyStore(it luckyimport.StorageItem, opts luckyimport.Options) (mt Mount, warnings []string, skip string) {
	mt = Mount{
		Key:      it.Key,
		Name:     it.Remark,
		Type:     it.Type,
		Enable:   it.Enable && opts.KeepEnabled,
		ReadOnly: !it.Writable,
	}
	switch it.Type {
	case luckyimport.StoreLocal:
		mt.Path = it.Params.LocalPath
	case luckyimport.StoreWebDAV:
		// 内置 WebDAV 后端已移除，Lucky 的 WebDAV 存储统一迁移为 rclone 类型。
		mt.Type = TypeRClone
		mt.URL = it.Params.WebDAVURL
		mt.MountPoint = legacyWebDAVMountPoint(&mt, 0)
		applyRCloneDefaults(&mt)
		mt.SkipVerify = it.Params.InsecureSkipVerify
		if !it.Params.WebDAVAnonymous {
			mt.Username, mt.Password = it.Params.WebDAVUser, it.Params.WebDAVPasswd
		}
		if it.Params.Proxy != "" {
			warnings = append(warnings, fmt.Sprintf("%s: 经 %s 代理访问暂不支持，将直接连接", it.Remark, it.Params.Proxy))
		}
	case luckyimport.StoreAliyunpan:
		// 阿里云盘授权经 Lucky 官方服务中转，Gately 不连接该服务
		return mt, nil, "阿里云盘存储暂不支持"
	default:
		return mt, nil, fmt.Sprintf("不支持的存储类型 %q", it.Type)
	}
	if it.SystemMount.Enable {
		warnings = append(warnings, fmt.Sprintf("%s: 挂载到系统目录 %s 由 rclone 挂载模块导入，这里只迁移存储本身", it.Remark, it.SystemMount.MountPoint))
	}
	return mt, warnings, ""
}

// convertLuckyRClone 把 Lucky rclone 配置中的 WebDAV 远程与系统挂载选项转换为 Gately 挂载点。
// 仅 WebDAV 远程可迁移；其他网盘类型在 Lucky 中依赖官方中转，Gately 不连接这些服务。
func convertLuckyRClone(it luckyimport.RCloneItem, opts luckyimport.Options) (mt Mount, warnings []string, skip string) {
	if typ := strings.ToLower(strings.TrimSpace(it.Type)); typ != "webdav" {
		return mt, nil, fmt.Sprintf("远程类型 %q 暂不支持，仅支持 webdav", it.Type)
	}
	sm := it.SystemMount
	mountPoint := strings.TrimSpace(sm.MountPoint)
	if mountPoint == "" {
		return mt, nil, "未配置系统挂载点"
	}
	mt = Mount{
		Key:        it.Key,
		Name:       it.Remark,
		Type:       TypeRClone,
		Enable:     it.Enable && opts.KeepEnabled,
		ReadOnly:   sm.ReadOnly,
		MountPoint: mountPoint,
		URL:        strings.TrimSpace(it.Params.URL),
		Username:   it.Params.User,
		Password:   it.Params.Pass,
		SkipVerify: it.HttpClienInsecureSkipVerify,
	}
	// SystemMount.Root 是远端 WebDAV 下的子目录，对应 rclone 的 webdav: 后路径。
	mt.RootPath = strings.Trim(strings.TrimSpace(sm.Root), "/")
	// Lucky 的厂商预设比 Gately 多，未覆盖的按 other 导入，避免校验失败丢弃整个挂载。
	vendor := strings.ToLower(strings.TrimSpace(it.Params.Vendor))
	switch vendor {
	case "", "other", "nextcloud", "owncloud", "sharepoint", "sharepoint-ntlm", "fastmail", "rclone":
		mt.Vendor = vendor
	default:
		mt.Vendor = "other"
		warnings = append(warnings, fmt.Sprintf("%s: 远端厂商 %q 暂不支持，已按 other 导入", it.Remark, it.Params.Vendor))
	}
	mt.BearerToken = it.Params.BearerToken
	mt.BearerTokenCommand = it.Params.BearerTokenCommand
	mt.Encoding = it.Params.Encoding
	mt.Headers = strings.Join(it.Params.Headers, ",")
	mt.PacerMinSleep = it.Params.PacerMinSleep
	mt.ChunkSize = it.Params.NextcloudChunkSize
	mt.UnixSocket = it.Params.UnixSocket

	mt.VFSCacheMode = strings.ToLower(strings.TrimSpace(sm.VFSCacheMode))
	mt.VFSCacheMaxSize = sm.VFSCacheMaxSize
	mt.VFSCacheMaxAge = sm.VFSCacheMaxAge
	mt.VFSCacheMinFree = sm.VFSCacheMinFree
	mt.DirCacheTime = sm.DirCacheTime
	mt.PollInterval = sm.PollInterval
	mt.ReadChunkSize = sm.VFSReadChunkSize
	mt.ReadChunkSizeMax = sm.VFSReadChunkLimit
	mt.ReadChunkStreams = strconv.Itoa(sm.VFSReadChunkStreams)
	mt.ReadAhead = sm.VFSReadAhead
	mt.WriteWait = sm.VFSWriteWait
	mt.WriteBack = sm.VFSWriteBack
	mt.ReadWait = sm.VFSReadWait
	mt.DiskSpaceTotal = sm.DiskSpaceTotalSize
	mt.VFSUsedIsSize = sm.UsedIsSize
	mt.VFSLinks = sm.VFSLinks

	mt.UID = strconv.Itoa(sm.UID)
	mt.GID = strconv.Itoa(sm.GID)
	mt.Umask = sm.Umask
	mt.DirPerms = sm.DirPerms
	mt.FilePerms = sm.FilePerms
	mt.LinkPerms = sm.LinkPerms
	mt.AllowOther = sm.AllowOther
	mt.AllowNonEmpty = sm.AllowNonEmpty
	mt.AllowRoot = sm.AllowRoot
	mt.DefaultPermissions = sm.DefaultPermissions
	mt.WritebackCache = sm.WriteBackCache
	mt.DirectIO = sm.DirectIO
	mt.AsyncRead = strconv.FormatBool(sm.AsyncRead)
	mt.DebugFUSE = sm.DebugFUSE
	mt.CaseInsensitive = sm.CaseInsensitive
	mt.MaxReadahead = sm.MaxReadAhead
	mt.DevName = sm.DeviceName
	mt.VolName = sm.VolumeName
	mt.AttrTimeout = sm.AttrTimeout
	mt.NoChecksum = sm.NoChecksum
	mt.NoSeek = sm.NoSeek
	mt.NoModTime = sm.NoModTime
	mt.ExtraArgs = strings.TrimSpace(sm.ExtraOptions + " " + sm.ExtraFlags)

	if it.Params.Proxy != "" {
		warnings = append(warnings, fmt.Sprintf("%s: 经 %s 代理访问暂不支持，将直接连接", it.Remark, it.Params.Proxy))
	}
	if it.HttpClientProxyAddr != "" {
		warnings = append(warnings, fmt.Sprintf("%s: HTTP 客户端代理暂不支持，将直接连接", it.Remark))
	}
	if sm.Daemon {
		warnings = append(warnings, fmt.Sprintf("%s: Lucky 的 daemon 模式已忽略，Gately 由进程管理器托管", it.Remark))
	}
	return mt, warnings, ""
}

// MountPath 返回本地挂载点的目录，供导入 Lucky FTP / WebDAV 用户时解析存储引用。
func (m *Module) MountPath(key string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mt := range m.cfg.Mounts {
		if mt.Key == key && (mt.Type == TypeLocal || mt.Type == TypeRClone) {
			if mt.Type == TypeRClone {
				return mt.MountPoint, true
			}
			return mt.Path, true
		}
	}
	return "", false
}
