package storage

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wangwanjie/gately/internal/config"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/luckyimport"
	"github.com/wangwanjie/gately/internal/module"
)

// rCloneDoc 按 lucky_rclone.lkcf 真实样本结构构造，覆盖 WebDAV 参数与 SystemMount/FUSE 选项。
func rCloneDoc(t *testing.T, mountPoint string) luckyimport.Document {
	t.Helper()
	raw, err := json.Marshal([]map[string]any{{
		"Key": "Lpx23645GwHT3qXb", "Type": "webdav", "Enable": true, "Remark": "alist",
		"Params": map[string]any{
			"url": "https://10.0.0.1:8888/dav", "user": "root", "pass": "pw",
			"vendor": "fastmail", "bearer_token": "token", "encoding": "Slash",
			"headers": []string{"X-Test: 1"}, "pacer_min_sleep": "10ms",
			"nextcloud_chunk_size": "10485760", "unix_socket": "",
		},
		"SystemMount": map[string]any{
			"Enable": true, "ReadOnly": false, "MountPoint": mountPoint,
			"Root":       "/remote.php/dav/files/user",
			"AllowOther": true, "AllowNonEmpty": true, "WriteBackCache": true,
			"DirectIO": true, "DebugFUSE": true, "AsyncRead": false,
			"VFSCacheMode": "writes", "VFSCacheMaxSize": "-1", "VFSCacheMaxAge": "3600s",
			"VFSCacheMinFree": "-1", "DirCacheTime": "100s", "PollInterval": "20s",
			"VFSReadChunkSize": "128M", "VFSReadChunkLimit": "-1", "VFSReadChunkStreams": 2,
			"VFSReadAhead": "1M", "VFSWriteBack": "5s", "VFSLinks": true, "UsedIsSize": true,
			"UID": 0, "GID": 0, "FilePerms": "0666", "DirPerms": "0777",
			"MaxReadAhead": "128K", "AttrTimeout": "1s", "DeviceName": "alist",
			"VolumeName": "alist", "NoChecksum": true, "NoSeek": true, "NoModTime": true,
			"Daemon": true, "ExtraOptions": "--low-level-retries 3",
		},
		"HttpClienInsecureSkipVerify": true, "HttpClientProxyAddr": "http://proxy:7890",
	}, {
		"Key": "pan", "Type": "aliyunpan", "Enable": true, "Remark": "pan",
		"SystemMount": map[string]any{"MountPoint": "/pan"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return luckyimport.Document{"RemoteList": raw}
}

func TestImportLuckyRClone(t *testing.T) {
	st, _ := config.Open(t.TempDir())
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logbuf.New(20, log.New(io.Discard, "", 0))}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	doc := rCloneDoc(t, dir)
	rep, err := m.ImportLucky(doc, luckyimport.Options{KeepEnabled: true})
	if err != nil || rep == nil {
		t.Fatalf("导入失败: %v %v", rep, err)
	}
	if rep.Found != 2 || rep.Imported != 1 {
		t.Fatalf("统计错误: %+v", rep)
	}
	got := m.cfg.Mounts[0]
	if got.Key != "Lpx23645GwHT3qXb" || got.Name != "alist" || got.Type != TypeRClone ||
		got.MountPoint != dir || got.URL != "https://10.0.0.1:8888/dav" ||
		got.Username != "root" || got.Password != "pw" || !got.SkipVerify || !got.Enable {
		t.Fatalf("rclone 挂载映射错误: %+v", got)
	}
	if got.RootPath != "remote.php/dav/files/user" {
		t.Fatalf("远端子目录未迁移: %q", got.RootPath)
	}
	if got.Vendor != "fastmail" || got.BearerToken != "token" || got.Encoding != "Slash" ||
		got.Headers != "X-Test: 1" || got.PacerMinSleep != "10ms" || got.ChunkSize != "10485760" {
		t.Fatalf("WebDAV 高级参数映射错误: %+v", got.RCloneOptions)
	}
	if got.VFSCacheMode != "writes" || got.VFSCacheMaxSize != "-1" ||
		got.ReadChunkSize != "128M" || got.ReadChunkStreams != "2" || got.WriteBack != "5s" ||
		!got.VFSLinks || !got.VFSUsedIsSize {
		t.Fatalf("VFS 参数映射错误: %+v", got.RCloneOptions)
	}
	if !got.AllowOther || !got.AllowNonEmpty || !got.WritebackCache || !got.DirectIO ||
		got.AsyncRead != "false" || !got.DebugFUSE || got.DevName != "alist" || got.VolName != "alist" ||
		got.ExtraArgs != "--low-level-retries 3" {
		t.Fatalf("FUSE 与手工参数映射错误: %+v", got.RCloneOptions)
	}
	if p, ok := m.MountPath("Lpx23645GwHT3qXb"); !ok || p != dir {
		t.Fatal("应能按 Lucky 远程 Key 查到 rclone 挂载点")
	}
	joined := strings.Join(rep.Warnings, "\n")
	for _, want := range []string{"代理", "daemon", "aliyunpan"} {
		if !strings.Contains(joined, want) {
			t.Errorf("缺少提示 %q:\n%s", want, joined)
		}
	}
	if rep, _ := m.ImportLucky(doc, luckyimport.Options{}); rep.Imported != 0 {
		t.Fatal("重复导入应跳过同名挂载")
	}
	// dry-run 只预览，不写入配置
	st2, _ := config.Open(t.TempDir())
	m2 := New()
	if err := m2.Init(module.Env{Store: st2, Logs: logbuf.New(20, log.New(io.Discard, "", 0))}); err != nil {
		t.Fatal(err)
	}
	rep2, err := m2.ImportLucky(doc, luckyimport.Options{DryRun: true})
	if err != nil || rep2.Imported != 1 || len(m2.cfg.Mounts) != 0 {
		t.Fatalf("dry-run 不应写入: %+v %v", rep2, err)
	}
}

func TestImportLuckyStorage(t *testing.T) {
	st, _ := config.Open(t.TempDir())
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logbuf.New(20, log.New(io.Discard, "", 0))}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	raw, _ := json.Marshal([]map[string]any{
		{"Key": "k1", "Remark": "share", "Enable": true, "Type": "local", "Writable": false, "Params": map[string]any{"LocalPath": dir},
			"SystemMount": map[string]any{"Enable": true, "MountPoint": "/mnt/x"}},
		{"Key": "k2", "Remark": "nas", "Enable": true, "Type": "webdav", "Writable": true,
			"Params": map[string]any{"WebDAVURL": "https://dav.example.com/", "WebDAVUser": "u", "WebDAVPasswd": "p", "InsecureSkipVerify": true, "Proxy": "socks5"}},
		{"Key": "k3", "Remark": "pan", "Enable": true, "Type": "aliyunpan", "Params": map[string]any{"AliyunpanRefreshToken": "r"}},
		{"Key": "k4", "Remark": "gone", "Enable": true, "Type": "local", "Params": map[string]any{"LocalPath": "/no/such/dir"}},
	})
	doc := luckyimport.Document{"List": raw, "AliyunpanConf": json.RawMessage(`{}`)}
	rep, err := m.ImportLucky(doc, luckyimport.Options{})
	if err != nil || rep == nil {
		t.Fatalf("导入失败: %v %v", rep, err)
	}
	if rep.Found != 4 || rep.Imported != 2 {
		t.Fatalf("统计错误: %+v", rep)
	}
	local, dav := m.cfg.Mounts[0], m.cfg.Mounts[1]
	if local.Key != "k1" || local.Name != "share" || local.Path != dir || !local.ReadOnly || local.Enable {
		t.Fatalf("本地存储映射错误: %+v", local)
	}
	if dav.Type != TypeRClone || dav.MountPoint == "" || dav.URL != "https://dav.example.com/" ||
		dav.Username != "u" || dav.Password != "p" || !dav.SkipVerify || dav.ReadOnly {
		t.Fatalf("WebDAV 存储应映射为 rclone: %+v", dav)
	}
	if p, ok := m.MountPath("k1"); !ok || p != dir {
		t.Fatal("应能按 Lucky 存储 Key 查到本地目录")
	}
	joined := strings.Join(rep.Warnings, "\n")
	for _, want := range []string{"系统目录", "socks5", "阿里云盘", "gone: 跳过"} {
		if !strings.Contains(joined, want) {
			t.Errorf("缺少提示 %q:\n%s", want, joined)
		}
	}
	if rep, _ := m.ImportLucky(doc, luckyimport.Options{}); rep.Imported != 0 {
		t.Fatal("重复导入应跳过同名存储")
	}
	if rep, _ := m.ImportLucky(luckyimport.Document{"List": raw}, luckyimport.Options{}); rep != nil {
		t.Fatal("缺少 AliyunpanConf 的配置不应被识别为存储管理")
	}
}

type secretsRouter struct{ mux *http.ServeMux }

func (tr secretsRouter) HandleFunc(p string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(p, " ")
	tr.mux.HandleFunc(method+" /api/storage"+path, h)
}

// TestMountSecrets 验证查看存储密码明文接口返回真实密码，挂载不存在时返回 404。
func TestMountSecrets(t *testing.T) {
	st, _ := config.Open(t.TempDir())
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logbuf.New(20, log.New(io.Discard, "", 0))}); err != nil {
		t.Fatal(err)
	}
	m.cfg.Mounts = []Mount{{Key: "k", Name: "nas", Type: TypeRClone, Password: "pw"}}
	mux := http.NewServeMux()
	m.Routes(secretsRouter{mux})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/storage/mounts/k/secrets", nil))
	var got map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got["password"] != "pw" {
		t.Fatalf("应返回密码明文: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/storage/mounts/missing/secrets", nil))
	if rec.Code != 404 {
		t.Fatalf("挂载不存在应返回 404，实际 %d", rec.Code)
	}
}
