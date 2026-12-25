package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wangwanjie/gately/internal/binstall"
	"github.com/wangwanjie/gately/internal/crud"
	"github.com/wangwanjie/gately/internal/fsperm"
	"github.com/wangwanjie/gately/internal/httpx"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
	"github.com/wangwanjie/gately/internal/outbound"
	"github.com/wangwanjie/gately/internal/proc"
)

// rcloneInstallConfig 是 rclone 可执行程序的共用配置。
type rcloneInstallConfig struct {
	// Binary 为自定义可执行文件路径，留空时优先使用固化在配置目录 bin/rclone 的版本
	// （内嵌版首次启动解压至此，在线安装与上传也会更新它），再回退到 PATH。
	Binary string `json:"binary,omitempty"`
	// Proxy 为下载 rclone 时使用的代理，留空时沿用全局“更新代理”
	Proxy string `json:"proxy,omitempty"`
	// CacheDir 为 rclone VFS 缓存根目录，留空时使用系统临时目录下的 gately-rclone。
	// 每个挂载点仍在此目录下使用独立子目录，避免串扰。
	CacheDir string `json:"cacheDir,omitempty"`
}

// RCloneOptions 是 rclone mount 的常用选项，按用途分组。
// 留空的项使用 rclone 自带默认值；其他未列出的参数可在 ExtraArgs 中手工填写，原样追加到命令行。
type RCloneOptions struct {
	// WebDAV 远端：厂商预设与协议兼容参数
	Vendor             string `json:"vendor,omitempty"`
	RootPath           string `json:"rootPath,omitempty"`
	BearerToken        string `json:"bearerToken,omitempty"`
	BearerTokenCommand string `json:"bearerTokenCommand,omitempty"`
	Encoding           string `json:"encoding,omitempty"`
	Headers            string `json:"headers,omitempty"`
	PacerMinSleep      string `json:"pacerMinSleep,omitempty"`
	ChunkSize          string `json:"chunkSize,omitempty"`
	UnixSocket         string `json:"unixSocket,omitempty"`
	// 缓存与 VFS
	VFSCacheMode     string `json:"vfsCacheMode,omitempty"`
	VFSCacheMaxSize  string `json:"vfsCacheMaxSize,omitempty"`
	VFSCacheMaxAge   string `json:"vfsCacheMaxAge,omitempty"`
	VFSCacheMinFree  string `json:"vfsCacheMinFree,omitempty"`
	DirCacheTime     string `json:"dirCacheTime,omitempty"`
	PollInterval     string `json:"pollInterval,omitempty"`
	ReadChunkSize    string `json:"readChunkSize,omitempty"`
	ReadChunkSizeMax string `json:"readChunkSizeMax,omitempty"`
	ReadChunkStreams string `json:"readChunkStreams,omitempty"`
	ReadAhead        string `json:"readAhead,omitempty"`
	WriteWait        string `json:"writeWait,omitempty"`
	WriteBack        string `json:"writeBack,omitempty"`
	ReadWait         string `json:"readWait,omitempty"`
	DiskSpaceTotal   string `json:"diskSpaceTotal,omitempty"`
	VFSUsedIsSize    bool   `json:"vfsUsedIsSize,omitempty"`
	VFSLinks         bool   `json:"vfsLinks,omitempty"`
	// 权限与 FUSE
	UID                string `json:"uid,omitempty"`
	GID                string `json:"gid,omitempty"`
	Umask              string `json:"umask,omitempty"`
	DirPerms           string `json:"dirPerms,omitempty"`
	FilePerms          string `json:"filePerms,omitempty"`
	LinkPerms          string `json:"linkPerms,omitempty"`
	AllowOther         bool   `json:"allowOther,omitempty"`
	AllowNonEmpty      bool   `json:"allowNonEmpty,omitempty"`
	AllowRoot          bool   `json:"allowRoot,omitempty"`
	DefaultPermissions bool   `json:"defaultPermissions,omitempty"`
	WritebackCache     bool   `json:"writebackCache,omitempty"`
	DirectIO           bool   `json:"directIO,omitempty"`
	AsyncRead          string `json:"asyncRead,omitempty"`
	DebugFUSE          bool   `json:"debugFUSE,omitempty"`
	CaseInsensitive    bool   `json:"caseInsensitive,omitempty"`
	MaxReadahead       string `json:"maxReadahead,omitempty"`
	VolName            string `json:"volName,omitempty"`
	// DevName 是 Linux FUSE 的文件系统名（mount/df 中显示）；留空时取挂载点的最后一段。
	// rclone 在 Linux 用 --devname 作为 FUSE FSName，--volname 仅在 Windows/macOS 生效。
	DevName string `json:"devName,omitempty"`
	// 额外 fuse 参数：选项传给 libfuse/WinFsp 的 -o，flags 为独立开关；用逗号分隔。
	FuseExtraOptions string `json:"fuseExtraOptions,omitempty"`
	ExtraFlags       string `json:"extraFlags,omitempty"`
	// 超时、重试与其它开关
	Timeout     string `json:"timeout,omitempty"`
	AttrTimeout string `json:"attrTimeout,omitempty"`
	Retries     int    `json:"retries,omitempty"`
	NoChecksum  bool   `json:"noChecksum,omitempty"`
	NoSeek      bool   `json:"noSeek,omitempty"`
	NoModTime   bool   `json:"noModTime,omitempty"`
	ExtraArgs   string `json:"extraArgs,omitempty"`
}

// rcloneRuntime 是一个 rclone 挂载点的运行时信息。
type rcloneRuntime struct {
	sup *proc.Supervisor
	// err 保存配置或可执行文件路径错误；进程自身退出由 Supervisor 自动重启并记录
	err string
	// mountPoint 记录启动时实际使用的挂载点，配置改路径后仍能卸载旧挂载
	mountPoint string
	// remoteName 记录 rclone 实际使用的配置段名，停止或改名后可定位 VFS 缓存目录
	remoteName string
	// cleanupMountPoint 是 Supervisor 每次重启前允许清理的挂载点。改路径后的首次
	// 启动不能清理新路径（可能属于别的挂载），进程真正启动后才允许后续重启清理。
	cleanupMu         sync.Mutex
	cleanupMountPoint string
}

func (rt *rcloneRuntime) setCleanupMountPoint(p string) {
	rt.cleanupMu.Lock()
	rt.cleanupMountPoint = p
	rt.cleanupMu.Unlock()
}

func (rt *rcloneRuntime) cleanupBeforeStart(log *logbuf.Logger) {
	rt.cleanupMu.Lock()
	p := rt.cleanupMountPoint
	rt.cleanupMu.Unlock()
	rcloneCleanupMount(p, log)
}

// rcloneView 是列表接口中附加的 rclone 运行状态。
type rcloneView struct {
	Running  bool   `json:"running"`
	PID      int    `json:"pid,omitempty"`
	Restarts int    `json:"restarts"`
	Error    string `json:"error,omitempty"`
	// LastExit 是 mount 进程最近一次退出的原因，启动失败时用于区分配置错误与 FUSE 问题
	LastExit string `json:"lastExit,omitempty"`
	// Generation 是配置变更期望代次，AppliedGeneration 是运行时已套用的代次。
	// 前端提交后轮询两者，避免把尚未重启完成的旧进程状态当成最终结果。
	Generation        uint64 `json:"generation,omitempty"`
	AppliedGeneration uint64 `json:"appliedGeneration,omitempty"`
}

// rcloneVisibleLastExit 只展示属于当前失败状态的原因。进程已经在跑时，LastExit
// 来自上一次尝试，展示出来会让人误以为当前挂载失败。
func rcloneVisibleLastExit(st proc.State, mounted bool) string {
	if mounted || st.Running || st.LastExit == "" || st.LastExit == "正常退出" {
		return ""
	}
	return st.LastExit
}

// rcloneReadinessError 返回挂载点未就绪的具体原因；进程启动后立即退出时
// Error 为空而原因记录在 LastExit，直接返回通用提示会掩盖真实错误。
func rcloneReadinessError(st proc.State) string {
	if st.Error != "" {
		return st.Error
	}
	if st.LastExit != "" && st.LastExit != "正常退出" {
		return st.LastExit
	}
	return ""
}

const (
	rcloneUnmountWait = 2 * time.Second
	rcloneUnmountPoll = 50 * time.Millisecond
)

// rclone 在退出时会先自行 umount；挂载点被其他进程占用时会打印这条错误，
// 随后 Gately 的 umount -l 仍会完成清理。只过滤这一条已知的良性日志，
// 不影响启动失败、认证失败等真正的挂载错误。
var rcloneBusyUnmountRe = regexp.MustCompile(`(?i)failed to unmount:.*(?:resource busy|device busy)`)

func rcloneLogLine(line string) string {
	if rcloneBusyUnmountRe.MatchString(line) {
		return ""
	}
	return proc.MaskURLPaths(line)
}

// rcloneCleanupMount 在重启前释放旧的 FUSE 挂载。umount -l 后内核清理是异步的，
// 固定 sleep 不足以消除 "transport endpoint is not connected"，这里轮询挂载表。
func rcloneCleanupMount(mountPoint string, log *logbuf.Logger) {
	if mountPoint == "" {
		return
	}
	rcloneUnmount(mountPoint)
	deadline := time.Now().Add(rcloneUnmountWait)
	for rcloneMountTableHas(mountPoint) && time.Now().Before(deadline) {
		time.Sleep(rcloneUnmountPoll)
	}
	if rcloneMountTableHas(mountPoint) && log != nil {
		log.Warnf("挂载点 %s 尚未释放，rclone 启动可能失败", mountPoint)
	}
}

// legacyWebDAVMountPoint 为旧版内置 WebDAV 挂载点生成独立的本地挂载目录。
// Key 可能来自手工编辑的配置，先清洗成安全的目录名，避免越出 gately-mounts。
func legacyWebDAVMountPoint(mt *Mount, index int) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.TrimSpace(mt.Key))
	if key == "" {
		key = fmt.Sprintf("webdav-%d", index)
	}
	return filepath.Join(os.TempDir(), "gately-mounts", key)
}

// applyRCloneDefaults 补齐旧 WebDAV 配置迁移时缺失的 rclone 常用参数，
// 与前端新建 rclone 挂载点的默认值保持一致。
func applyRCloneDefaults(mt *Mount) {
	o := &mt.RCloneOptions
	for _, pair := range []struct {
		dst *string
		def string
	}{
		{&o.VFSCacheMode, "writes"},
		{&o.VFSCacheMaxSize, "-1"},
		{&o.VFSCacheMaxAge, "3600s"},
		{&o.VFSCacheMinFree, "-1"},
		{&o.DirCacheTime, "300s"},
		{&o.PollInterval, "60s"},
		{&o.ReadChunkSize, "128M"},
		{&o.ReadChunkSizeMax, "-1"},
		{&o.ReadChunkStreams, "0"},
		{&o.ReadAhead, "1M"},
		{&o.WriteWait, "1s"},
		{&o.WriteBack, "5s"},
		{&o.ReadWait, "20ms"},
		{&o.DiskSpaceTotal, "-1"},
		{&o.DirPerms, "0777"},
		{&o.FilePerms, "0666"},
		{&o.LinkPerms, "0666"},
		{&o.MaxReadahead, "128K"},
		{&o.AttrTimeout, "1s"},
		{&o.Timeout, "1m"},
	} {
		if strings.TrimSpace(*pair.dst) == "" {
			*pair.dst = pair.def
		}
	}
	if o.Retries == 0 {
		o.Retries = 3
	}
}

// mountView 在挂载点配置之外附带只读的运行状态。
type mountView struct {
	*Mount
	RClone *rcloneView `json:"rclone,omitempty"`
}

// validateRClone 校验并规范化 rclone 挂载点。
func validateRClone(mt *Mount) error {
	u := strings.TrimSpace(mt.URL)
	if u != "" {
		if parsed, err := parseHTTPURL(u); err != nil {
			return err
		} else {
			mt.URL = parsed
		}
	}
	if mt.URL == "" {
		return errors.New("WebDAV 地址不能为空")
	}
	mt.MountPoint = strings.TrimSpace(mt.MountPoint)
	if !filepath.IsAbs(mt.MountPoint) {
		return errors.New("挂载点需为绝对路径（Linux 如 /x，Windows 如 C:\\mount）")
	}
	if err := fsperm.CheckExposable(mt.MountPoint); err != nil {
		return err
	}
	// 允许 Gately 自动创建挂载目录：OpenWrt 上挂载点通常是 /x 这类新建目录。
	// Windows 盘符（X:\）由 WinFsp 在挂载时提供，盘符本身不存在，MkdirAll 会失败。
	if !isWinDriveRoot(mt.MountPoint) {
		if err := os.MkdirAll(mt.MountPoint, 0o755); err != nil {
			return fmt.Errorf("创建挂载目录失败: %w", err)
		}
	}
	mt.Path = ""
	mt.Domain = ""
	mt.Username = strings.TrimSpace(mt.Username)
	o := &mt.RCloneOptions
	o.VFSCacheMode = strings.ToLower(strings.TrimSpace(o.VFSCacheMode))
	switch o.VFSCacheMode {
	case "", "off", "minimal", "writes", "full":
	default:
		return errors.New("VFS 缓存模式只能是 off、minimal、writes 或 full")
	}
	o.Vendor = strings.ToLower(strings.TrimSpace(o.Vendor))
	switch o.Vendor {
	case "", "other", "nextcloud", "owncloud", "sharepoint", "sharepoint-ntlm", "fastmail", "rclone":
	default:
		return errors.New("WebDAV 厂商只能是 other、nextcloud、owncloud、sharepoint、sharepoint-ntlm、fastmail 或 rclone")
	}
	// 根路径是 webdav: 之后的远端子目录，统一去掉两端斜杠
	o.RootPath = strings.Trim(strings.TrimSpace(o.RootPath), "/")
	if o.Retries < 0 {
		return errors.New("重试次数不能为负数")
	}
	if v := strings.TrimSpace(o.ReadChunkStreams); v != "" {
		if _, err := strconv.Atoi(v); err != nil {
			return errors.New("并发块数必须是整数")
		}
	}
	// 权限项复用已有的八进制校验文案，避免引入待翻译文案
	for _, v := range []string{o.Umask, o.DirPerms, o.FilePerms} {
		if s := strings.TrimSpace(v); s != "" {
			if _, err := strconv.ParseUint(s, 8, 32); err != nil {
				return errors.New("权限必须是八进制数字，例如 755")
			}
		}
	}
	if len(mt.ExtraArgs) > 4096 {
		return errors.New("手工参数不能超过 4096 个字符")
	}
	if _, err := splitArgs(mt.ExtraArgs); err != nil {
		return err
	}
	return nil
}

// parseHTTPURL 校验 rclone 使用的 WebDAV 地址。
func parseHTTPURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("WebDAV 地址需以 http:// 或 https:// 开头")
	}
	return u.String(), nil
}

// rcloneCacheDir 返回固定的缓存根目录。每个挂载点通过独立的 rclone 配置段获得
// 稳定名称，rclone 会在根目录下的 vfs/<名称> 与 vfsMeta/<名称> 中缓存，
// 不再产生挂载 key 或 webdav{随机哈希} 这类目录。
// 默认使用系统临时目录（Linux 上即 /tmp/gately-rclone），可在程序设置中自定义。
// 调用方需持有 m.mu（syncRClone 与 rcloneSpecLocked 均已持有）。
func (m *Module) rcloneCacheDir(_ string) string {
	root := strings.TrimSpace(m.cfg.Install.CacheDir)
	if root == "" {
		root = filepath.Join(os.TempDir(), "gately-rclone")
	}
	return root
}

// prepareRCloneCacheDirs 创建 vfs 与 vfsMeta 两个顶层目录，并清理旧版本按挂载 key
// 分层、且里面仍有 webdav{随机名} 的残留目录。
func prepareRCloneCacheDirs(root string) error {
	for _, name := range []string{"vfs", "vfsMeta"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		children, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, child := range children {
			if child.IsDir() && strings.HasPrefix(child.Name(), "webdav{") {
				_ = os.RemoveAll(filepath.Join(dir, child.Name()))
			}
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "vfs" || entry.Name() == "vfsMeta" {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		for _, name := range []string{"vfs", "vfsMeta"} {
			children, err := os.ReadDir(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			for _, child := range children {
				if child.IsDir() && strings.HasPrefix(child.Name(), "webdav{") {
					_ = os.RemoveAll(dir)
					break
				}
			}
		}
	}
	return nil
}

// removeRCloneCache 删除某个命名 remote 对应的 VFS 缓存。只在进程停止并卸载后调用，
// 避免清理仍被 rclone 使用的缓存文件。remote 已经过清洗，这里再校验一次防止误删。
func removeRCloneCache(cacheRoot, remote string) {
	if cacheRoot == "" || remote == "" || remote == "." || remote == ".." || filepath.Base(remote) != remote {
		return
	}
	for _, name := range []string{"vfs", "vfsMeta"} {
		_ = os.RemoveAll(filepath.Join(cacheRoot, name, remote))
	}
}

// safeRCloneName 把挂载名称清洗成可作为 rclone 配置段名的稳定标识。
func safeRCloneName(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	n := strings.Trim(b.String(), "_")
	if n == "" {
		return "gately"
	}
	runes := []rune(n)
	if len(runes) > 48 {
		n = string(runes[:48])
	}
	return n
}

// rcloneRemoteName 返回挂载点的固定 remote 名。同名挂载才追加短 key 后缀去重。
func rcloneRemoteName(mt *Mount, mounts []Mount) string {
	base := "gately_" + safeRCloneName(mt.Name)
	name := safeRCloneName(mt.Name)
	seen := 0
	for i := range mounts {
		if safeRCloneName(mounts[i].Name) != name {
			continue
		}
		if mounts[i].Key == mt.Key {
			break
		}
		seen++
	}
	if seen > 0 {
		key := mt.Key
		if len(key) > 6 {
			key = key[:6]
		}
		base += "_" + key
	}
	return base
}

// rcloneConfigPath 返回每个挂载点独立的空凭据配置文件，放在配置目录 bin 下，
// 不会被只收集 JSON 的配置备份带走。
func rcloneConfigPath(storeDir, key string) string {
	safe := filepath.Base(strings.ReplaceAll(strings.ReplaceAll(key, "/", "_"), "\\", "_"))
	if safe == "." || safe == ".." || safe == "" {
		safe = "default"
	}
	return filepath.Join(storeDir, "bin", ".rclone-config", safe+".conf")
}

// writeRCloneConfig 写入命名 remote 配置，取代随机 webdav{...} 远端名。
func writeRCloneConfig(path, remote string, mt *Mount) error {
	if err := passwordLocked(mt.Password); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%s]\n", remote)
	write := func(key, value string) {
		if v := strings.TrimSpace(value); v != "" {
			fmt.Fprintf(&b, "%s = %s\n", key, strings.ReplaceAll(v, "\n", " "))
		}
	}
	write("type", "webdav")
	write("url", mt.URL)
	write("user", mt.Username)
	if mt.Password != "" {
		obscured, err := rcloneObscure(mt.Password)
		if err != nil {
			return fmt.Errorf("加密 rclone 密码失败: %w", err)
		}
		write("pass", obscured)
	}
	for _, pair := range []struct{ key, value string }{
		{"vendor", mt.Vendor}, {"bearer_token", mt.BearerToken},
		{"bearer_token_command", mt.BearerTokenCommand}, {"encoding", mt.Encoding},
		{"headers", mt.Headers}, {"pacer_min_sleep", mt.PacerMinSleep},
		{"nextcloud_chunk_size", mt.ChunkSize},
	} {
		write(pair.key, pair.value)
	}
	return fsperm.WriteFile(path, []byte(b.String()), 0o600)
}

// validateRCloneCacheDir 校验自定义缓存根目录：必须是绝对路径，且不能位于
// Gately 配置目录内（缓存是可再生的，不应混入配置或备份）。
func validateRCloneCacheDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("缓存目录需为绝对路径")
	}
	if inside := fsperm.Inside(dir); inside != "" {
		return errors.New("缓存目录不能在 Gately 配置目录内")
	}
	return nil
}

// splitArgs 按 shell 习惯拆分手工参数：支持单引号、双引号与反斜杠转义。
// 不使用 shell 执行，参数原样传给 exec.Command，因此不会带来命令注入风险。
func splitArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	escaped, started := false, false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, started = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if escaped {
		return nil, errors.New("手工参数末尾的反斜杠缺少转义字符")
	}
	if quote != 0 {
		return nil, errors.New("手工参数中的引号没有闭合")
	}
	if started {
		out = append(out, cur.String())
	}
	return out, nil
}

// buildRCloneArgs 生成 rclone mount 的命令行。凭据写在独立的 0600 配置文件中，
// 不出现在命令行里；remoteName 是稳定命名，避免 webdav{随机哈希} 缓存目录。
func buildRCloneArgs(mt *Mount, cacheDir, remoteName string) ([]string, error) {
	remote := remoteName + ":"
	if root := strings.Trim(strings.TrimSpace(mt.RootPath), "/"); root != "" {
		remote += root
	}
	args := []string{"mount", remote, mt.MountPoint}
	o := mt.RCloneOptions

	// seen 记录已输出的 flag 名。同一个参数可能被结构化字段、fuse 扩展框和
	// 手工参数同时设置；rclone 对重复 flag 通常取最后一次，导致界面显示的值
	// 与实际生效值不一致，这里统一按“结构化字段优先”去重。
	seen := map[string]bool{}
	addFlag := func(name string, values ...string) {
		if seen[name] {
			return
		}
		seen[name] = true
		args = append(args, "--"+name)
		args = append(args, values...)
	}
	addKV := func(name, value string) {
		if v := strings.TrimSpace(value); v != "" && v != "-1" {
			addFlag(name, v)
		}
	}
	addEq := func(name, value string) {
		if seen[name] {
			return
		}
		seen[name] = true
		args = append(args, "--"+name+"="+value)
	}
	if mt.ReadOnly {
		seen["read-only"] = true
		args = append(args, "--read-only")
	}
	if cacheDir != "" {
		seen["cache-dir"] = true
		args = append(args, "--cache-dir", cacheDir)
	}
	// Linux 的 mount/df 显示 rclone 的 --devname（FUSE FSName），默认用挂载点最后一段，
	// 例如 /alist 显示为 alist，避免默认的 webdav{bgheC}: 这类随机名。
	// --volname 只在 Windows/macOS 生效，留空时也用同一名称。
	devName := strings.TrimSpace(o.DevName)
	if devName == "" {
		devName = strings.TrimSpace(o.VolName)
	}
	if devName == "" {
		devName = filepath.Base(filepath.Clean(mt.MountPoint))
		if devName == "." || devName == string(filepath.Separator) || devName == "" {
			devName = "rclone"
		}
	}
	if devName != "" {
		addEq("devname", devName)
	}
	if v := strings.TrimSpace(o.VolName); v != "" {
		addEq("volname", v)
	} else {
		addEq("volname", devName)
	}
	// async-read 是布尔 flag，必须用 --async-read=false 形式；用空格分隔会把 false 当成
	// mount 的第三个位置参数，导致 rclone 以“needs 2 arguments maximum”立即退出。
	if v := strings.TrimSpace(o.AsyncRead); v == "true" || v == "false" {
		addEq("async-read", v)
	}
	for _, pair := range []struct{ flag, value string }{
		{"vfs-cache-mode", o.VFSCacheMode},
		{"vfs-cache-max-size", o.VFSCacheMaxSize},
		{"vfs-cache-max-age", o.VFSCacheMaxAge},
		{"vfs-cache-min-free-space", o.VFSCacheMinFree},
		{"dir-cache-time", o.DirCacheTime},
		{"poll-interval", o.PollInterval},
		{"vfs-read-chunk-size", o.ReadChunkSize},
		{"vfs-read-chunk-size-limit", o.ReadChunkSizeMax},
		{"vfs-read-chunk-streams", o.ReadChunkStreams},
		{"vfs-read-ahead", o.ReadAhead},
		{"vfs-write-back", o.WriteBack},
		{"vfs-disk-space-total-size", o.DiskSpaceTotal},
		{"attr-timeout", o.AttrTimeout},
		{"timeout", o.Timeout},
		{"uid", o.UID},
		{"gid", o.GID},
		{"umask", o.Umask},
		{"dir-perms", o.DirPerms},
		{"file-perms", o.FilePerms},
		{"link-perms", o.LinkPerms},
		{"max-read-ahead", o.MaxReadahead},
	} {
		addKV(pair.flag, pair.value)
	}
	// vfs-write-wait / vfs-read-wait 只在不使用磁盘缓存时生效（rclone 文档），
	// 写缓存模式下输出它们只会误导，不传给 rclone。
	mode := strings.ToLower(strings.TrimSpace(o.VFSCacheMode))
	if mode == "" || mode == "off" {
		addKV("vfs-write-wait", o.WriteWait)
		addKV("vfs-read-wait", o.ReadWait)
	}
	for _, pair := range []struct {
		flag string
		on   bool
	}{
		{"allow-other", o.AllowOther},
		{"allow-non-empty", o.AllowNonEmpty},
		{"allow-root", o.AllowRoot},
		{"default-permissions", o.DefaultPermissions},
		{"write-back-cache", o.WritebackCache},
		{"direct-io", o.DirectIO},
		{"debug-fuse", o.DebugFUSE},
		{"vfs-used-is-size", o.VFSUsedIsSize},
		{"vfs-links", o.VFSLinks},
		{"no-checksum", o.NoChecksum},
		{"no-seek", o.NoSeek},
		{"no-modtime", o.NoModTime},
	} {
		if pair.on {
			addFlag(pair.flag)
		}
	}
	if o.CaseInsensitive {
		// rclone 的该参数是 Tristate，用等号形式避免被当成位置参数
		addEq("mount-case-insensitive", "true")
	}
	if o.Retries > 0 {
		addFlag("retries", strconv.Itoa(o.Retries))
	}
	// fuse 扩展框的项与结构化字段可能指向同一个底层参数，例如
	// max_readahead=256k 对应 --max-read-ahead，debug 对应 --debug-fuse。
	// 已由结构化字段输出的项直接跳过，避免同一参数被设置两次。
	fuseEquiv := map[string]string{
		"max_readahead": "max-read-ahead", "attr_timeout": "attr-timeout",
		"debug": "debug-fuse", "allow_root": "allow-root", "allow_other": "allow-other",
		"allow_non_empty": "allow-non-empty", "default_permissions": "default-permissions",
		"direct_io": "direct-io", "writeback_cache": "write-back-cache",
		"async_read": "async-read", "uid": "uid", "gid": "gid", "umask": "umask",
		"fsname": "devname", "volname": "volname",
	}
	for _, group := range []string{o.FuseExtraOptions, o.ExtraFlags} {
		for _, item := range strings.Split(group, ",") {
			v := strings.TrimSpace(item)
			if v == "" {
				continue
			}
			key := strings.TrimSpace(strings.SplitN(v, "=", 2)[0])
			if flag, ok := fuseEquiv[strings.TrimPrefix(key, "-")]; ok {
				if seen[flag] {
					continue
				}
				seen[flag] = true
			}
			args = append(args, "--fuse-flag="+v)
		}
	}
	extra, err := splitArgs(o.ExtraArgs)
	if err != nil {
		return nil, err
	}
	// 手工参数最后追加：已被结构化字段设置的 flag 不再输出，否则 rclone 取
	// 最后一次的值，界面上的专门字段会形同虚设。fuse-flag 等可重复参数保留。
	repeatable := map[string]bool{"fuse-flag": true, "filter": true, "exclude": true, "include": true, "bwlimit": true}
	for i := 0; i < len(extra); i++ {
		arg := extra[i]
		if !strings.HasPrefix(arg, "--") {
			args = append(args, arg)
			continue
		}
		name := strings.TrimPrefix(arg, "--")
		name = strings.TrimPrefix(name, "-")
		if idx := strings.IndexByte(name, '='); idx >= 0 {
			name = name[:idx]
		}
		if repeatable[name] {
			args = append(args, arg)
			continue
		}
		if seen[name] {
			// --flag value 形式要连带跳过它的值；负数也是值（如 --retries -1）
			if !strings.Contains(arg, "=") && i+1 < len(extra) {
				next := extra[i+1]
				looksNegative := len(next) > 1 && next[0] == '-' && next[1] >= '0' && next[1] <= '9'
				if !strings.HasPrefix(next, "-") || looksNegative {
					i++
				}
			}
			continue
		}
		seen[name] = true
		args = append(args, arg)
	}
	return args, nil
}

// rcloneObscureKey 与 rclone fs/config/obscure 包中的固定密钥一致。
var rcloneObscureKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

// rcloneObscure 按 rclone 的 obscure 算法加密明文：AES-CTR + 随机 IV + base64.RawURLEncoding。
// rclone 从配置段环境变量读取密码时要求该格式，否则会以 "couldn't decrypt password" 退出。
func rcloneObscure(value string) (string, error) {
	plaintext := []byte(value)
	block, err := aes.NewCipher(rcloneObscureKey)
	if err != nil {
		return "", err
	}
	out := make([]byte, aes.BlockSize+len(plaintext))
	if _, err := io.ReadFull(rand.Reader, out[:aes.BlockSize]); err != nil {
		return "", err
	}
	cipher.NewCTR(block, out[:aes.BlockSize]).XORKeyStream(out[aes.BlockSize:], plaintext)
	return base64.RawURLEncoding.EncodeToString(out), nil
}

// rcloneEnv 只传递配置文件路径与全局选项。WebDAV 凭据写入 0600 的独立配置文件，
// 既不在命令行中暴露，也能让 rclone 使用固定的 remote 名称。
func rcloneEnv(mt *Mount, confPath string) ([]string, error) {
	env := []string{}
	if confPath != "" {
		env = append(env, "RCLONE_CONFIG="+confPath)
	}
	if mt != nil {
		if v := strings.TrimSpace(mt.UnixSocket); v != "" {
			env = append(env, "RCLONE_UNIX_SOCKET="+v)
		}
		if mt.SkipVerify {
			env = append(env, "RCLONE_NO_CHECK_CERTIFICATE=true")
		}
	}
	return env, nil
}

// rcloneSpecLocked 构造进程规格，调用方需持有 m.mu。
func (m *Module) rcloneSpecLocked(key string, mt *Mount, remoteName string) (proc.Spec, error) {
	if err := rclonePreflight(); err != nil {
		return proc.Spec{}, err
	}
	// 首次启动时挂载目录（如 /alist 或任意自定义路径）可能还不存在：
	// validateRClone 只在编辑保存配置时调用，直接从磁盘加载配置启动 rclone 会报
	// "cannot open: <mountPoint>: no such file or directory"。
	// 启动挂载前按配置补齐目录，无需手工点一次编辑/保存才能挂载。
	if mt.MountPoint != "" {
		if !filepath.IsAbs(mt.MountPoint) {
			return proc.Spec{}, errors.New("挂载点需为绝对路径（Linux 如 /x，Windows 如 C:\\mount）")
		}
		if !isWinDriveRoot(mt.MountPoint) {
			if err := os.MkdirAll(mt.MountPoint, 0o755); err != nil {
				return proc.Spec{}, fmt.Errorf("创建挂载目录失败: %w", err)
			}
		}
	}
	bin, err := proc.Resolve(m.cfg.Install.Binary, m.store.Dir(), "rclone")
	if err != nil {
		// 用户显式指定了无效路径时不降级，避免误用内置版本掩盖配置错误
		if m.cfg.Install.Binary != "" {
			return proc.Spec{}, err
		}
		// 未找到外部程序时，使用固化到 bin/rclone 的编译时内嵌精简版
		bin, err = m.embeddedRClonePath()
		if err != nil {
			return proc.Spec{}, fmt.Errorf("查找 rclone 失败: %w", err)
		}
	}
	confPath := rcloneConfigPath(m.store.Dir(), key)
	if err := writeRCloneConfig(confPath, remoteName, mt); err != nil {
		return proc.Spec{}, err
	}
	args, err := buildRCloneArgs(mt, m.rcloneCacheDir(key), remoteName)
	if err != nil {
		return proc.Spec{}, err
	}
	logger := m.logs.Logger(storageLogSource(mt.Name))
	snapshot := *mt
	env, err := rcloneEnv(&snapshot, confPath)
	if err != nil {
		return proc.Spec{}, err
	}
	return proc.Spec{
		Path:    bin,
		Args:    args,
		Env:     env,
		Module:  ID,
		Name:    snapshot.Name,
		OnStart: func() { logger.Infof("已将 %s 挂载到 %s", snapshot.URL, snapshot.MountPoint) },
		LogLine: rcloneLogLine,
	}, nil
}

// markRCloneWant 在配置写入后立刻登记期望代次；crud 回调持有 m.mu，不能在此锁 m.mu。
func (m *Module) markRCloneWant(key string) {
	m.rcloneGenMu.Lock()
	defer m.rcloneGenMu.Unlock()
	m.rcloneGen++
	m.rcloneWant[key] = m.rcloneGen
}

// markRCloneApplied 由异步同步器在本次启停完成后调用。
func (m *Module) markRCloneApplied(key string, gen uint64) {
	m.rcloneGenMu.Lock()
	defer m.rcloneGenMu.Unlock()
	m.rcloneApplied[key] = gen
}

// syncRClone 按当前配置启动、重启或停止某个挂载点的 rclone 进程。
// 由 crud 的变更回调异步调用：回调执行时持有 m.mu，不能在其中等待进程退出。
func (m *Module) syncRClone(key string) {
	m.rcloneMu.Lock()
	defer m.rcloneMu.Unlock()

	m.rcloneGenMu.Lock()
	gen := m.rcloneWant[key]
	m.rcloneGenMu.Unlock()
	defer m.markRCloneApplied(key, gen)

	moduleEnabled := m.Enabled()
	m.mu.Lock()
	mt := m.coll.Find(key)
	rt := m.rclone[key]
	oldMountPoint, oldRemoteName := "", ""
	if rt != nil {
		oldMountPoint, oldRemoteName = rt.mountPoint, rt.remoteName
	}
	mountPoint, remoteName := "", ""
	if mt != nil {
		mountPoint = mt.MountPoint
		if mt.Type == TypeRClone {
			remoteName = rcloneRemoteName(mt, m.cfg.Mounts)
		}
	}
	cacheRoot := m.rcloneCacheDir("")
	if !moduleEnabled || mt == nil || mt.Type != TypeRClone || !mt.Enable {
		m.dropBackend(key)
		delete(m.rclone, key)
		if remoteName == "" {
			remoteName = oldRemoteName
		}
		m.mu.Unlock()
		if rt != nil {
			rt.sup.Stop()
		}
		// 只卸载本实例实际启动过的挂载点；新配置的路径可能已被别的挂载占用，不能碰
		rcloneCleanupMount(oldMountPoint, nil)
		// 卡片停用或删除后释放缓存；仅关闭整个功能模块时保留缓存，重新开启后可继续使用。
		if moduleEnabled {
			removeRCloneCache(cacheRoot, remoteName)
		}
		return
	}
	logSource := storageLogSource(mt.Name)
	var spec proc.Spec
	var err error
	if err = prepareRCloneCacheDirs(cacheRoot); err == nil {
		spec, err = m.rcloneSpecLocked(key, mt, remoteName)
	}
	if rt == nil {
		rt = &rcloneRuntime{sup: proc.New(m.logs.Logger(logSource))}
		m.rclone[key] = rt
	}
	rt.mountPoint = mountPoint
	rt.remoteName = remoteName
	rt.err = ""
	if err != nil {
		rt.err = err.Error()
	}
	// 同路径编辑属于本实例重挂，允许 Supervisor 每次启动前清理；改到新路径时
	// 首次启动不能碰新路径，避免卸掉别人的挂载。
	sameMountPoint := oldMountPoint != "" && mountPoint != "" &&
		filepath.Clean(oldMountPoint) == filepath.Clean(mountPoint)
	if sameMountPoint {
		rt.setCleanupMountPoint(mountPoint)
	} else {
		rt.setCleanupMountPoint("")
	}
	m.mu.Unlock()

	logger := m.logs.Logger(logSource)
	rt.sup.Stop()
	if err != nil {
		rcloneCleanupMount(oldMountPoint, logger)
		if oldRemoteName != "" && oldRemoteName != remoteName {
			removeRCloneCache(cacheRoot, oldRemoteName)
		}
		logger.Errorf("无法启动 rclone: %v", err)
		return
	}
	if !sameMountPoint {
		rcloneCleanupMount(oldMountPoint, logger)
	}
	if oldRemoteName != "" && oldRemoteName != remoteName {
		// 卡片改名后旧 remote 的缓存不再使用，新缓存由 rclone 启动时重建。
		removeRCloneCache(cacheRoot, oldRemoteName)
	}
	spec.Before = func() { rt.cleanupBeforeStart(logger) }
	rt.sup.Start(spec)
	// 进程已接管该挂载点，之后的异常重启可以安全清理它。
	rt.setCleanupMountPoint(mountPoint)
}

// stopAllRClone 停止全部 rclone 挂载进程并卸载挂载点。
func (m *Module) stopAllRClone() {
	m.rcloneMu.Lock()
	defer m.rcloneMu.Unlock()
	m.mu.Lock()
	type stopped struct {
		sup        *proc.Supervisor
		mountPoint string
	}
	runtimes := make([]stopped, 0, len(m.rclone))
	for _, rt := range m.rclone {
		runtimes = append(runtimes, stopped{sup: rt.sup, mountPoint: rt.mountPoint})
	}
	m.rclone = map[string]*rcloneRuntime{}
	m.mu.Unlock()
	for _, rt := range runtimes {
		rt.sup.Stop()
		rcloneCleanupMount(rt.mountPoint, nil)
	}
}

// viewLocked 在列表输出中附加 rclone 运行状态，调用方需持有 m.mu。
func (m *Module) viewLocked(mt *Mount) any {
	v := *mt
	v.Password = crud.Mask(v.Password)
	v.BearerToken = crud.Mask(v.BearerToken)
	v.BearerTokenCommand = crud.Mask(v.BearerTokenCommand)
	v.Headers = crud.Mask(v.Headers)
	if mt.Type != TypeRClone {
		return v
	}
	m.rcloneGenMu.Lock()
	gen, appliedGen := m.rcloneWant[mt.Key], m.rcloneApplied[mt.Key]
	m.rcloneGenMu.Unlock()
	out := &mountView{Mount: &v}
	// 以内核中的真实挂载为准：rclone 以 --daemon 启动、或由外部脚本挂载时，
	// 进程已退出但挂载目录依然可用，不能报告为“未运行”。
	mounted := rcloneMounted(mt.MountPoint)
	if rt := m.rclone[mt.Key]; rt != nil {
		st := rt.sup.State()
		out.RClone = &rcloneView{
			Running: st.Running || mounted, PID: st.PID, Restarts: st.Restarts,
			LastExit:   rcloneVisibleLastExit(st, mounted),
			Generation: gen, AppliedGeneration: appliedGen,
		}
		if mounted {
			out.RClone.Error, out.RClone.LastExit = "", ""
		} else {
			out.RClone.Error = rt.err
			// 进程已在运行仅挂载探测暂未通过时，不要拿上次退出的旧原因当当前错误
			if out.RClone.Error == "" && !st.Running {
				out.RClone.Error = rcloneReadinessError(st)
			}
		}
	} else {
		out.RClone = &rcloneView{
			Running:    mounted,
			Generation: gen, AppliedGeneration: appliedGen,
		}
	}
	return out
}

// rcloneRoutes 注册 rclone 在线安装接口。
func (m *Module) rcloneRoutes(r module.Router) {
	m.install.Register(r)
	// WinFsp 是 rclone 在 Windows 挂载盘符必需的系统组件，使用独立前缀避免与 rclone 的 /install 冲突
	m.winfsp.RegisterAt(r, "/winfsp/install")
	r.HandleFunc("POST /rclone/upload", m.handleRCloneUpload)
	// 查询适配当前平台的最新版 rclone 下载直链；按 GitHub Releases latest 解析，
	// 上游发布包名或版本变化后无需改这里，避免硬编码官网下载路径。
	r.HandleFunc("GET /rclone/download-url", func(w http.ResponseWriter, req *http.Request) {
		latest, err := m.install.CheckLatest(req.Context())
		if err != nil && latest.AssetURL == "" {
			httpx.Error(w, http.StatusBadGateway, "查询 rclone 最新版本失败: %v", err)
			return
		}
		httpx.OK(w, map[string]any{
			"url":     latest.AssetURL,
			"version": latest.Version,
			"error":   latest.Error,
		})
	})
	r.HandleFunc("GET /rclone", func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		bin := strings.TrimSpace(m.cfg.Install.Binary)
		cacheDir := strings.TrimSpace(m.cfg.Install.CacheDir)
		m.mu.Unlock()
		httpx.OK(w, map[string]string{"binary": bin, "cacheDir": cacheDir, "defaultCacheDir": filepath.Join(os.TempDir(), "gately-rclone")})
	})
	r.HandleFunc("PUT /rclone", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Binary   string `json:"binary"`
			CacheDir string `json:"cacheDir"`
		}
		if err := httpx.ReadJSON(req, &body); err != nil {
			httpx.Error(w, http.StatusBadRequest, "%v", err)
			return
		}
		body.Binary = strings.TrimSpace(body.Binary)
		body.CacheDir = strings.TrimSpace(body.CacheDir)
		if body.CacheDir != "" {
			if err := validateRCloneCacheDir(body.CacheDir); err != nil {
				httpx.Error(w, http.StatusBadRequest, "%v", err)
				return
			}
		}
		m.mu.Lock()
		old, oldCache := m.cfg.Install.Binary, m.cfg.Install.CacheDir
		m.cfg.Install.Binary = body.Binary
		m.cfg.Install.CacheDir = body.CacheDir
		if err := m.saveConfig(); err != nil {
			m.cfg.Install.Binary, m.cfg.Install.CacheDir = old, oldCache
			m.mu.Unlock()
			httpx.Error(w, http.StatusInternalServerError, "保存失败: %v", err)
			return
		}
		keys := make([]string, 0)
		for _, mt := range m.cfg.Mounts {
			if mt.Type == TypeRClone && mt.Enable {
				keys = append(keys, mt.Key)
			}
		}
		m.mu.Unlock()
		if err := prepareRCloneCacheDirs(m.rcloneCacheDir("")); err != nil {
			m.logs.Add(logbuf.LevelWarn, "", fmt.Sprintf("cannot prepare rclone cache dirs: %v", err))
		}
		for _, k := range keys {
			m.syncRClone(k)
		}
		httpx.OK(w, map[string]bool{"ok": true})
	})
}

const maxRCloneUpload = 256 << 20

// rcloneExecutable 只做基础的可执行格式校验，避免把网页等文本文件当成 rclone 保存。
func rcloneExecutable(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	return (data[0] == 0x7f && data[1] == 'E' && data[2] == 'L' && data[3] == 'F') ||
		(data[0] == 'M' && data[1] == 'Z') ||
		(data[0] == 0xfe && data[1] == 0xed) ||
		(data[0] == 0xce && data[1] == 0xfa)
}

// handleRCloneUpload 接收用户从 rclone 官网下载的二进制，保存到配置目录 bin 并立即生效。
func (m *Module) handleRCloneUpload(w http.ResponseWriter, req *http.Request) {
	req.Body = http.MaxBytesReader(w, req.Body, maxRCloneUpload+(1<<20))
	if err := req.ParseMultipartForm(32 << 20); err != nil {
		httpx.Error(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	defer req.MultipartForm.RemoveAll()
	f, _, err := req.FormFile("file")
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRCloneUpload+1))
	if err != nil || len(data) > maxRCloneUpload {
		httpx.Error(w, http.StatusRequestEntityTooLarge, "文件不能超过 %d MB", maxRCloneUpload>>20)
		return
	}
	if !rcloneExecutable(data) {
		httpx.Error(w, http.StatusBadRequest, "格式错误")
		return
	}

	binDir := filepath.Join(m.store.Dir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		httpx.Error(w, http.StatusInternalServerError, "保存失败: %v", err)
		return
	}
	name := "rclone"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(binDir, name)
	// 备份旧二进制：配置保存失败时还原，避免磁盘程序与配置指向的程序不一致
	oldBin, readOldErr := os.ReadFile(path)
	hadBin := readOldErr == nil
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		httpx.Error(w, http.StatusInternalServerError, "保存失败: %v", err)
		return
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.Remove(tmp)
		httpx.Error(w, http.StatusInternalServerError, "保存失败: %v", err)
		return
	}
	// Windows 不允许 Rename 覆盖已存在的文件
	_ = os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		httpx.Error(w, http.StatusInternalServerError, "保存失败: %v", err)
		return
	}

	// 清空自定义路径，让刚上传的 bin/rclone 优先生效，再重启所有启用的挂载。
	m.mu.Lock()
	oldBinary := m.cfg.Install.Binary
	m.cfg.Install.Binary = ""
	err = m.saveConfig()
	if err != nil {
		m.cfg.Install.Binary = oldBinary
		// 磁盘文件已被替换，配置保存失败时还原，避免实际程序与配置不一致
		if hadBin {
			_ = os.WriteFile(path, oldBin, 0o755)
		} else {
			_ = os.Remove(path)
		}
	}
	keys := make([]string, 0)
	if err == nil {
		for _, mt := range m.cfg.Mounts {
			if mt.Type == TypeRClone && mt.Enable {
				keys = append(keys, mt.Key)
			}
		}
	}
	m.mu.Unlock()
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "保存失败: %v", err)
		return
	}
	for _, k := range keys {
		m.syncRClone(k)
	}
	httpx.OK(w, map[string]any{"ok": true, "binary": path})
}

// newRCloneInstaller 创建 rclone 在线安装器。
func (m *Module) newRCloneInstaller() *binstall.Installer {
	return binstall.New(rcloneInstallSpec(), binstall.Options{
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
			if err := m.saveConfig(); err != nil {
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

// SetHTTPClient 实现 module.HTTPClientAware。
func (m *Module) SetHTTPClient(fn func() *http.Client) {
	if fn != nil {
		m.httpClient = fn
	}
}

// ProgramInstallers 返回 rclone 安装器，供全局更新检查使用。
func (m *Module) ProgramInstallers() []*binstall.Installer {
	if m.install == nil {
		return nil
	}
	return []*binstall.Installer{m.install}
}

// defaultHTTPClient 是未注入时的兜底客户端。
func defaultHTTPClient() *http.Client { return outbound.DefaultClient() }
