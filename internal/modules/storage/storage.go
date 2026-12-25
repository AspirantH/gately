// Package storage 实现存储挂载与文件管理：登记本地目录、远程 WebDAV 或 SMB 共享作为挂载点，
// 并提供浏览器内的文件浏览、上传、下载、新建目录、重命名与删除。
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wangwanjie/gately/internal/binstall"
	"github.com/wangwanjie/gately/internal/config"
	"github.com/wangwanjie/gately/internal/crud"
	"github.com/wangwanjie/gately/internal/fsperm"
	"github.com/wangwanjie/gately/internal/httpx"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
	"github.com/wangwanjie/gately/internal/storagecrypto"
)

// ID 是模块标识。
const ID = "storage"

// 挂载类型。
const (
	TypeLocal = "local"
	TypeSMB   = "smb"
	// TypeRClone 通过 rclone mount 把远程 WebDAV 挂载为本地目录
	TypeRClone = "rclone"
	// legacyTypeWebDAV 是旧版内置 WebDAV 后端的类型值，加载与写入时统一迁移为 rclone。
	legacyTypeWebDAV = "webdav"
)

// Mount 是一个存储挂载点。
type Mount struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Group 为列表中的分组名称，只影响管理界面的展示，留空为未分组
	Group  string `json:"group"`
	Type   string `json:"type"`
	Remark string `json:"remark"`
	Enable bool   `json:"enable"`
	// ReadOnly 为 true 时文件管理拒绝一切写操作
	ReadOnly bool `json:"readOnly"`

	// Path 是本地目录（绝对路径），Type 为 local 时使用
	Path string `json:"path"`

	// 以下字段在 Type 为 rclone 或 smb 时使用；rclone 的 URL 为 WebDAV 地址，smb 的 URL 形如 smb://主机[:端口]/共享名[/子目录]
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	// SkipVerify 仅 rclone 使用
	SkipVerify bool `json:"skipVerify"`
	// Domain 是 SMB 认证所用的域或工作组，仅 smb 使用，通常留空
	Domain string `json:"domain,omitempty"`

	// MountPoint 是 rclone 把远程 WebDAV 挂载到的本地目录，如 /x
	MountPoint string `json:"mountPoint,omitempty"`
	// RCloneOptions 是 rclone mount 的常用选项与手工参数
	RCloneOptions
}

type fileConfig struct {
	Mounts         []Mount             `json:"mounts"`
	Install        rcloneInstallConfig `json:"install,omitempty"`
	PasswordCrypto *storagecrypto.Meta `json:"passwordCrypto,omitempty"`
}

// Validate 校验并规范化挂载点。
func (mt *Mount) Validate() error {
	if err := crud.NormalizeGroup(&mt.Group); err != nil {
		return err
	}
	mt.Name = strings.TrimSpace(mt.Name)
	if mt.Name == "" {
		return errors.New("名称不能为空")
	}
	// 旧版内置 WebDAV 类型统一按 rclone 处理，外部脚本仍可用旧值提交但不会再走 DAV 后端
	if mt.Type == legacyTypeWebDAV {
		mt.Type = TypeRClone
		if strings.TrimSpace(mt.MountPoint) == "" {
			mt.MountPoint = legacyWebDAVMountPoint(mt, 0)
		}
	}
	// 只有 rclone 类型保留这些字段；从 rclone 改为其他类型时不留下残留配置
	mountPoint, opts := mt.MountPoint, mt.RCloneOptions
	mt.MountPoint, mt.RCloneOptions = "", RCloneOptions{}
	switch mt.Type {
	case TypeLocal:
		mt.Path = strings.TrimSpace(mt.Path)
		st, err := os.Stat(mt.Path)
		if err != nil || !strings.HasPrefix(mt.Path, "/") && !isWinAbs(mt.Path) {
			return errors.New("本地目录需为已存在的绝对路径")
		}
		if !st.IsDir() {
			return errors.New("本地路径不是目录")
		}
		mt.URL, mt.Username, mt.Password, mt.SkipVerify, mt.Domain = "", "", "", false, ""
	case TypeSMB:
		addr, share, sub, err := parseSMB(mt.URL)
		if err != nil {
			return err
		}
		// 规范化地址：默认端口 445 不写出，子目录去掉多余的斜杠
		host, port, _ := net.SplitHostPort(addr)
		if port == "445" {
			addr = host
			if strings.Contains(host, ":") {
				addr = "[" + host + "]"
			}
		}
		// parseSMB 返回的共享名与子目录已解码，交给 url.URL 重新转义，
		// 否则含 %、#、? 的目录或 IPv6 zone 存盘后再次解析会指向别处或解析失败
		p := "/" + share
		if sub != "" {
			p += "/" + sub
		}
		mt.URL = (&url.URL{Scheme: "smb", Host: addr, Path: p}).String()
		mt.Domain = strings.TrimSpace(mt.Domain)
		mt.Path, mt.SkipVerify = "", false
	case TypeRClone:
		mt.MountPoint, mt.RCloneOptions = mountPoint, opts
		if err := validateRClone(mt); err != nil {
			return err
		}
	default:
		return errors.New("存储类型无效")
	}
	return nil
}

// validate 在 Validate 之外再拒绝是 Gately 配置目录或位于其中的本地目录：配置目录里有会话签名密钥，
// 挂载后可经文件管理读出。包含配置目录的目录可以挂载，配置目录在文件管理中被自动隐藏（见 localBackend）。
// 新增、修改、复制与导入都经过这里。
func validate(mt *Mount) error {
	if err := mt.Validate(); err != nil {
		return err
	}
	if mt.Type == TypeLocal {
		return fsperm.CheckExposable(mt.Path)
	}
	return nil
}

func isWinAbs(p string) bool {
	return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// isWinDriveRoot 判断是否为 Windows 盘符根目录（X:\ 或 X:/）。
func isWinDriveRoot(p string) bool {
	return len(p) == 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// cachedBackend 跟踪正在使用的后端：配置变更淘汰旧后端时，
// 先等所有在途文件操作退出，避免 os.Root 被提前关闭。
type cachedBackend struct {
	backend
	ops     int
	retired bool
}

// Module 是存储模块。
type Module struct {
	// enabled 由管理后台的功能模块开关注入；关闭后其它模块不能再经导出接口使用存储挂载
	enabled  atomic.Bool
	mu       sync.Mutex
	store    *config.Store
	logs     *logbuf.Buffer
	cfg      fileConfig
	backends map[string]*cachedBackend
	coll     *crud.Collection[Mount]
	// storageKey 是主口令派生出的本地密钥，不写入任何 JSON 配置，因此不会随备份泄露。
	storageKey []byte

	// rclone 按挂载点 key 保存托管进程；rcloneMu 串行化启动、重启与停止，避免并发交错
	rcloneMu sync.Mutex
	rclone   map[string]*rcloneRuntime
	// rcloneWant/rcloneApplied 记录配置变更代次：回调里立刻递增 want，
	// 异步 syncRClone 完成后写入 applied，列表接口据此告诉前端状态是否已套用最新配置。
	// 使用独立锁：crud 的 Changed 回调持有 m.mu，不能再锁 m.mu。
	rcloneGenMu   sync.Mutex
	rcloneGen     uint64
	rcloneWant    map[string]uint64
	rcloneApplied map[string]uint64
	install       *binstall.Installer
	winfsp        *binstall.Installer
	// httpClient 返回下载 rclone 使用的 HTTP 客户端，由框架按“更新代理”设置注入
	httpClient func() *http.Client
}

// New 创建模块。
func New() *Module {
	m := &Module{
		backends:      map[string]*cachedBackend{},
		rclone:        map[string]*rcloneRuntime{},
		rcloneWant:    map[string]uint64{},
		rcloneApplied: map[string]uint64{},
		httpClient:    defaultHTTPClient,
	}
	m.enabled.Store(true)
	return m
}

// SetEnabled 由管理后台按功能模块开关设置；存储模块被关闭后导出接口不再提供挂载点。
func (m *Module) SetEnabled(on bool) { m.enabled.Store(on) }

// Enabled 返回存储挂载模块是否启用。
func (m *Module) Enabled() bool { return m.enabled.Load() }

// storageLogSource 是挂载点操作日志的来源标签，与 rclone 进程日志保持一致。
func storageLogSource(name string) string {
	if name == "" {
		return "挂载"
	}
	return "挂载/" + name
}

// mountName 返回挂载点名称，供文件操作日志标注来源。
func (m *Module) mountName(key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mt := m.coll.Find(key); mt != nil {
		return mt.Name
	}
	return key
}

// LogSources 实现 module.LogSourcer：列出全部挂载点（含未启动的），
// 让日志页来源下拉可以选择还没有访问记录的挂载点。
func (m *Module) LogSources() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.cfg.Mounts)+1)
	out = append(out, "挂载")
	for _, mt := range m.cfg.Mounts {
		out = append(out, storageLogSource(mt.Name))
	}
	return out
}

// ID 实现 module.Module。
func (m *Module) ID() string { return ID }

// Title 实现 module.Module。
func (m *Module) Title() string { return "存储挂载" }

// Init 实现 module.Module。
func (m *Module) Init(env module.Env) error {
	m.store, m.logs = env.Store, env.Logs
	if _, err := m.store.Load(ID, &m.cfg); err != nil {
		return err
	}
	m.initPasswords()
	if err := prepareRCloneCacheDirs(m.rcloneCacheDir("")); err != nil {
		m.logs.Add(logbuf.LevelWarn, "", fmt.Sprintf("cannot prepare rclone cache dirs: %v", err))
	}
	if m.migrateLegacyWebDAV() {
		if err := m.saveConfig(); err != nil {
			return err
		}
	}
	m.install = m.newRCloneInstaller()
	m.winfsp = m.newWinFspInstaller()
	m.coll = &crud.Collection[Mount]{
		Mu:       &m.mu,
		Items:    &m.cfg.Mounts,
		Save:     m.saveConfig,
		Key:      func(mt *Mount) *string { return &mt.Key },
		Enabled:  func(mt *Mount) *bool { return &mt.Enable },
		Group:    func(mt *Mount) *string { return &mt.Group },
		Validate: validate,
		Merge: func(old, updated *Mount) {
			crud.KeepSecret(old.Password, &updated.Password)
			crud.KeepSecret(old.BearerToken, &updated.BearerToken)
			crud.KeepSecret(old.BearerTokenCommand, &updated.BearerTokenCommand)
			crud.KeepSecret(old.Headers, &updated.Headers)
		},
		Copy: func(src, dst *Mount) {
			crud.KeepSecret(src.Password, &dst.Password)
			crud.KeepSecret(src.BearerToken, &dst.BearerToken)
			crud.KeepSecret(src.BearerTokenCommand, &dst.BearerTokenCommand)
			crud.KeepSecret(src.Headers, &dst.Headers)
		},
		View: m.viewLocked,
		// 查看被脱敏的凭据明文（按写权限鉴权）
		Secrets: func(mt *Mount) map[string]string {
			return map[string]string{
				"password": mt.Password, "bearerToken": mt.BearerToken,
				"bearerTokenCommand": mt.BearerTokenCommand, "headers": mt.Headers,
			}
		},
		Changed: func(key string) { m.markRCloneWant(key); go m.syncRClone(key) },
		Removed: func(key string) { m.markRCloneWant(key); go m.syncRClone(key) },
	}
	// 升级前保存的挂载点没有经过上面的校验：目录是配置目录或位于其中的不再提供访问（见 open），这里提示用户修改；
	// 包含配置目录的照常提供，配置目录被自动隐藏（见 localBackend），同样记一条说明
	for _, mt := range m.cfg.Mounts {
		if mt.Type != TypeLocal {
			continue
		}
		if fsperm.Inside(mt.Path) != "" {
			m.logs.AddFields(logbuf.LevelWarn, "", fmt.Sprintf("挂载点 %s 的目录 %s 与 Gately 的配置目录重叠，已停止提供访问，请改为其他目录", mt.Name, mt.Path), logbuf.Fields{logbuf.FieldObj: mt.Key})
		} else if fsperm.Contains(mt.Path) != "" {
			m.logs.AddFields(logbuf.LevelInfo, "", fmt.Sprintf("挂载点 %s 的目录 %s 包含 Gately 的配置目录，配置目录已自动隐藏，其余文件照常提供", mt.Name, mt.Path), logbuf.Fields{logbuf.FieldObj: mt.Key})
		}
	}
	return nil
}

// migrateLegacyWebDAV 把旧版内置 WebDAV 挂载点迁移为 rclone 类型。
// 迁移在 Init 中完成，老配置、备份恢复和手工编辑的配置都会经过这里。
func (m *Module) migrateLegacyWebDAV() bool {
	changed := false
	for i := range m.cfg.Mounts {
		mt := &m.cfg.Mounts[i]
		if mt.Type != legacyTypeWebDAV {
			continue
		}
		mt.Type = TypeRClone
		if strings.TrimSpace(mt.MountPoint) == "" {
			mt.MountPoint = legacyWebDAVMountPoint(mt, i)
		}
		applyRCloneDefaults(mt)
		if err := validate(mt); err != nil {
			m.logs.Add(logbuf.LevelWarn, "", fmt.Sprintf("挂载点 %s 已从内置 WebDAV 迁移到 rclone，但配置无效（%v），已暂时停用；请检查 WebDAV 地址与挂载点", mt.Name, err))
			mt.Enable = false
		} else {
			m.logs.Add(logbuf.LevelInfo, "", fmt.Sprintf("挂载点 %s 已从内置 WebDAV 迁移到 rclone，本地挂载点 %s", mt.Name, mt.MountPoint))
		}
		changed = true
	}
	return changed
}

// Start 实现 module.Module，启动已启用的 rclone 挂载。
func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	keys := make([]string, 0, len(m.cfg.Mounts))
	for _, mt := range m.cfg.Mounts {
		if mt.Type == TypeRClone && mt.Enable {
			keys = append(keys, mt.Key)
		}
	}
	m.mu.Unlock()
	for _, k := range keys {
		m.syncRClone(k)
	}
	return nil
}

// Stop 实现 module.Module。
func (m *Module) Stop() error {
	m.stopAllRClone()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.backends {
		m.dropBackend(k)
	}
	return nil
}

// dropBackend 淘汰缓存的后端，调用方需持有 mu。
// 若还有文件操作正在使用它，只标记为退役，由最后一个操作退出时关闭。
func (m *Module) dropBackend(key string) {
	cb, ok := m.backends[key]
	if !ok {
		return
	}
	delete(m.backends, key)
	cb.retired = true
	if cb.ops == 0 {
		_ = cb.Close()
	}
}

// Summary 实现 module.Summarizer。
func (m *Module) Summary() []module.SummaryItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	enabled := 0
	for _, mt := range m.cfg.Mounts {
		if mt.Enable {
			enabled++
		}
	}
	return []module.SummaryItem{{Label: "启用的挂载点", Value: fmt.Sprintf("%d / %d", enabled, len(m.cfg.Mounts))}}
}

// open 返回挂载点对应的后端（惰性创建并缓存），write 为 true 时要求挂载可写。
// 调用方必须在操作结束后调用返回的 release，否则配置变更时无法安全关闭旧后端。
func (m *Module) open(key string, write bool) (backend, func(), error) {
	if !m.Enabled() {
		return nil, nil, errors.New("存储挂载不可用")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mt := m.coll.Find(key)
	if mt == nil {
		return nil, nil, errors.New("挂载点不存在")
	}
	if !mt.Enable {
		return nil, nil, errors.New("挂载点已停用")
	}
	if write && mt.ReadOnly {
		return nil, nil, errors.New("挂载点为只读")
	}
	if cb, ok := m.backends[key]; ok {
		cb.ops++
		return cb.backend, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			cb.ops--
			if cb.ops == 0 && cb.retired {
				_ = cb.Close()
			}
		}, nil
	}
	var b backend
	var err error
	if err := passwordLocked(mt.Password); err != nil {
		return nil, nil, err
	}
	switch mt.Type {
	case TypeLocal:
		// 保存时已拒绝；这里兜住升级前保存的挂载点，以及保存之后目录才被换成指向配置目录的符号链接的情况
		// （后端按挂载点缓存，修改或停用挂载点后重新打开时再次检查）
		if err := fsperm.CheckExposable(mt.Path); err != nil {
			return nil, nil, err
		}
		b, err = newLocal(mt.Path)
	case TypeSMB:
		b, err = newSMB(mt.URL, mt.Username, mt.Password, mt.Domain)
	case TypeRClone:
		// 进程未就绪时按本地目录打开会看到空目录；但 daemon 或外部启动的挂载
		// 虽无托管进程却真实可用，以内核挂载状态为准，不能拒绝访问。
		mounted := rcloneMounted(mt.MountPoint)
		rt := m.rclone[key]
		if rt == nil {
			if !mounted {
				return nil, nil, errors.New("rclone 挂载尚未启动")
			}
		} else {
			if rt.err != "" && !mounted {
				return nil, nil, errors.New(rt.err)
			}
			if st := rt.sup.State(); !st.Running && !mounted {
				if reason := rcloneReadinessError(st); reason != "" {
					return nil, nil, errors.New(reason)
				}
				return nil, nil, errors.New("rclone 挂载尚未就绪，请检查 rclone 安装与 FUSE 环境")
			}
		}
		if err := fsperm.CheckExposable(mt.MountPoint); err != nil {
			return nil, nil, err
		}
		b, err = newLocal(mt.MountPoint)
	default:
		return nil, nil, fmt.Errorf("不支持的存储类型 %q", mt.Type)
	}
	if err != nil {
		return nil, nil, err
	}
	cb := &cachedBackend{backend: b, ops: 1}
	m.backends[key] = cb
	return b, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		cb.ops--
		if cb.ops == 0 && cb.retired {
			_ = cb.Close()
		}
	}, nil
}

// fail 把后端错误转换为 HTTP 响应。
func fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, errNotFound):
		status = http.StatusNotFound
	case errors.Is(err, os.ErrPermission):
		status = http.StatusForbidden
	case errors.Is(err, os.ErrExist):
		status = http.StatusConflict
		err = errors.New("同名文件或目录已存在")
	}
	httpx.Error(w, status, "%v", err)
}

// guard 先取后端再执行 fn；挂载点问题统一返回 400。
func (m *Module) guard(w http.ResponseWriter, key string, write bool) (backend, func()) {
	b, release, err := m.open(key, write)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "%v", err)
		return nil, nil
	}
	return b, release
}

// Routes 实现 module.Module。
func (m *Module) Routes(r module.Router) {
	m.coll.Register(r, "/mounts")
	m.rcloneRoutes(r)
	m.registerPasswordRoutes(r)

	r.HandleFunc("GET /files/{key}/list", func(w http.ResponseWriter, req *http.Request) {
		b, release := m.guard(w, req.PathValue("key"), false)
		if b == nil {
			return
		}
		defer release()
		p := cleanPath(req.URL.Query().Get("path"))
		entries, err := b.List(p)
		if err != nil {
			m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Warnf("浏览失败 %s: %v", p, err)
			fail(w, err)
			return
		}
		m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Infof("浏览 %s（%d 项）", p, len(entries))
		httpx.OK(w, map[string]any{"path": p, "entries": entries})
	})

	r.HandleFunc("GET /files/{key}/download", func(w http.ResponseWriter, req *http.Request) {
		b, release := m.guard(w, req.PathValue("key"), false)
		if b == nil {
			return
		}
		defer release()
		p := cleanPath(req.URL.Query().Get("path"))
		rc, size, mod, err := b.Open(p)
		if err != nil {
			m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Warnf("下载失败 %s: %v", p, err)
			fail(w, err)
			return
		}
		defer rc.Close()
		m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Infof("下载 %s（%d 字节）", p, size)
		name := path.Base(p)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Content-Type", "application/octet-stream")
		if size >= 0 {
			w.Header().Set("Content-Length", fmt.Sprint(size))
		}
		if !mod.IsZero() {
			w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
		}
		_, _ = io.Copy(w, rc)
	})

	// 上传：multipart 流式读取，不把整个文件载入内存
	r.HandleFunc("POST /files/{key}/upload", func(w http.ResponseWriter, req *http.Request) {
		b, release := m.guard(w, req.PathValue("key"), true)
		if b == nil {
			return
		}
		defer release()
		dir := cleanPath(req.URL.Query().Get("path"))
		mr, err := req.MultipartReader()
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "%v", err)
			return
		}
		// 前端逐个文件上传，并在 size 参数中给出文件大小（远程 WebDAV 需要 Content-Length）
		size := int64(-1)
		if v := req.URL.Query().Get("size"); v != "" {
			if _, err := fmt.Sscan(v, &size); err != nil {
				size = -1
			}
		}
		saved := 0
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, "%v", err)
				return
			}
			name := path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
			if part.FileName() == "" || name == "." || name == "/" {
				continue
			}
			if err := b.Put(path.Join(dir, name), part, size); err != nil {
				m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Warnf("上传 %s 失败: %v", name, err)
				fail(w, err)
				return
			}
			saved++
		}
		m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Infof("上传 %d 个文件到 %s", saved, dir)
		httpx.OK(w, map[string]int{"saved": saved})
	})

	r.HandleFunc("POST /files/{key}/mkdir", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		if err := httpx.ReadJSON(req, &body); err != nil {
			httpx.Error(w, http.StatusBadRequest, "%v", err)
			return
		}
		b, release := m.guard(w, req.PathValue("key"), true)
		if b == nil {
			return
		}
		defer release()
		if err := b.Mkdir(cleanPath(body.Path)); err != nil {
			m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Warnf("新建目录 %s 失败: %v", body.Path, err)
			fail(w, err)
			return
		}
		m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Infof("新建目录 %s", body.Path)
		httpx.OK(w, map[string]bool{"ok": true})
	})

	r.HandleFunc("POST /files/{key}/rename", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		if err := httpx.ReadJSON(req, &body); err != nil {
			httpx.Error(w, http.StatusBadRequest, "%v", err)
			return
		}
		b, release := m.guard(w, req.PathValue("key"), true)
		if b == nil {
			return
		}
		defer release()
		if err := b.Rename(cleanPath(body.From), cleanPath(body.To)); err != nil {
			m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Warnf("重命名 %s → %s 失败: %v", body.From, body.To, err)
			fail(w, err)
			return
		}
		m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Infof("重命名 %s → %s", body.From, body.To)
		httpx.OK(w, map[string]bool{"ok": true})
	})

	r.HandleFunc("DELETE /files/{key}", func(w http.ResponseWriter, req *http.Request) {
		b, release := m.guard(w, req.PathValue("key"), true)
		if b == nil {
			return
		}
		defer release()
		p := cleanPath(req.URL.Query().Get("path"))
		if err := b.Remove(p); err != nil {
			m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Warnf("删除 %s 失败: %v", p, err)
			fail(w, err)
			return
		}
		m.logs.Logger(storageLogSource(m.mountName(req.PathValue("key")))).Infof("删除 %s", p)
		httpx.OK(w, map[string]bool{"ok": true})
	})
}
