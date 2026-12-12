package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wangwanjie/gately/internal/binstall"
	"github.com/wangwanjie/gately/internal/crud"
	"github.com/wangwanjie/gately/internal/fsperm"
	"github.com/wangwanjie/gately/internal/proc"
)

func TestRCloneLogLineFiltersBusyUnmount(t *testing.T) {
	busy := "ERROR : /alist: Failed to unmount: exit status 1: fusermount3: failed to unmount /alist: Resource busy"
	if got := rcloneLogLine(busy); got != "" {
		t.Errorf("退出时的 Resource busy 提示应被过滤，实际 %q", got)
	}
	real := "ERROR : /alist: Failed to open: auth failed"
	if got := rcloneLogLine(real); got != real {
		t.Errorf("真正的挂载错误不应被过滤，实际 %q", got)
	}
}

func TestRCloneAssetName(t *testing.T) {
	cases := []struct {
		p    binstall.Platform
		want string
	}{
		{binstall.Platform{OS: "linux", Arch: "amd64"}, "rclone-v1.76.0-linux-amd64.zip"},
		{binstall.Platform{OS: "linux", Arch: "arm64"}, "rclone-v1.76.0-linux-arm64.zip"},
		{binstall.Platform{OS: "linux", Arch: "arm", ARM: "7"}, "rclone-v1.76.0-linux-arm-v7.zip"},
		{binstall.Platform{OS: "linux", Arch: "arm", ARM: "6"}, "rclone-v1.76.0-linux-arm-v6.zip"},
		{binstall.Platform{OS: "darwin", Arch: "amd64"}, "rclone-v1.76.0-osx-amd64.zip"},
		{binstall.Platform{OS: "darwin", Arch: "arm64"}, "rclone-v1.76.0-osx-arm64.zip"},
		{binstall.Platform{OS: "windows", Arch: "amd64"}, "rclone-v1.76.0-windows-amd64.zip"},
	}
	for _, c := range cases {
		got, err := rcloneAssetName("v1.76.0", c.p)
		if err != nil {
			t.Errorf("%v: %v", c.p, err)
			continue
		}
		if got != c.want {
			t.Errorf("rcloneAssetName(%v) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestSplitArgs(t *testing.T) {
	got, err := splitArgs(`--foo "a b" --bar='c d' plain\ space`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--foo", "a b", "--bar=c d", "plain space"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitArgs = %q, want %q", got, want)
	}
	for _, bad := range []string{`"unclosed`, `abc\`, `'oops`} {
		if _, err := splitArgs(bad); err == nil {
			t.Errorf("splitArgs(%q) 应报错", bad)
		}
	}
}

func TestBuildRCloneArgs(t *testing.T) {
	mt := &Mount{
		Type:       TypeRClone,
		URL:        "https://nas.example.com/dav",
		MountPoint: "/x",
		ReadOnly:   true,
		RCloneOptions: RCloneOptions{
			VFSCacheMode: "minimal",
			DirCacheTime: "10m",
			Retries:      5,
			AllowOther:   true,
			ExtraArgs:    `--bwlimit "1M" --no-traverse`,
		},
	}
	args, err := buildRCloneArgs(mt, "/cfg/cache/rclone/k1", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"mount", "gately_test:", "/x",
		"--read-only", "--cache-dir", "/cfg/cache/rclone/k1",
		"--devname=x", "--volname=x",
		"--vfs-cache-mode", "minimal", "--dir-cache-time", "10m",
		"--allow-other", "--retries", "5",
		"--bwlimit", "1M", "--no-traverse",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %q, want %q", args, want)
	}
	envList, err := rcloneEnv(mt, "/tmp/rclone.conf")
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Join(envList, "\n")
	if !strings.Contains(env, "RCLONE_CONFIG=/tmp/rclone.conf") {
		t.Errorf("环境变量缺少配置文件路径: %s", env)
	}
	for _, arg := range args {
		if strings.Contains(arg, "nas.example.com") {
			t.Errorf("地址不应出现在命令行: %q", arg)
		}
	}
}

func TestBuildRCloneArgsNewOptions(t *testing.T) {
	mt := &Mount{
		Type: TypeRClone, URL: "https://nas.example.com/dav", MountPoint: "/x",
		RCloneOptions: RCloneOptions{
			WriteWait: "1s", ReadWait: "20ms", DiskSpaceTotal: "10G", LinkPerms: "0666",
			FuseExtraOptions: "attr_timeout=1s,max_readahead=256k", ExtraFlags: "debug,allow_root",
		},
	}
	args, err := buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--vfs-write-wait 1s", "--vfs-read-wait 20ms", "--vfs-disk-space-total-size 10G",
		"--link-perms 0666", "--fuse-flag=attr_timeout=1s", "--fuse-flag=max_readahead=256k",
		"--fuse-flag=debug", "--fuse-flag=allow_root",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("命令行缺少 %q: %s", want, joined)
		}
	}
}

func TestBuildRCloneArgsDeduplicates(t *testing.T) {
	mt := &Mount{
		Type: TypeRClone, URL: "https://nas.example.com/dav", MountPoint: "/x",
		RCloneOptions: RCloneOptions{
			VFSCacheMode: "off", WriteWait: "1s", ReadWait: "20ms",
			AttrTimeout: "1s", MaxReadahead: "128K", DebugFUSE: true, AllowRoot: true,
			FuseExtraOptions: "attr_timeout=2s,max_readahead=256k,custom_opt=1",
			ExtraFlags:       "debug,allow_root,custom_flag",
			ExtraArgs:        "--attr-timeout 3s --debug-fuse --custom-arg v",
		},
	}
	args, err := buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	count := func(s string) int {
		n := 0
		for _, a := range args {
			if a == s {
				n++
			}
		}
		return n
	}
	for _, single := range []string{
		"--attr-timeout", "--max-read-ahead", "--debug-fuse", "--allow-root",
		"--vfs-write-wait", "--vfs-read-wait", "--custom-arg",
	} {
		if n := count(single); n != 1 {
			t.Errorf("%s 出现 %d 次，期望 1 次: %q", single, n, strings.Join(args, " "))
		}
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--fuse-flag=custom_opt=1", "--fuse-flag=custom_flag"} {
		if !strings.Contains(joined, want) {
			t.Errorf("独立 fuse 项 %q 不应被去掉: %s", want, joined)
		}
	}
	for _, dropped := range []string{"--fuse-flag=attr_timeout=2s", "--fuse-flag=max_readahead=256k", "--fuse-flag=debug", "--fuse-flag=allow_root"} {
		if strings.Contains(joined, dropped) {
			t.Errorf("重复项 %q 应被去掉: %s", dropped, joined)
		}
	}
	if strings.Contains(joined, "--attr-timeout 3s") {
		t.Errorf("手工参数中的重复 attr-timeout 应被去掉: %s", joined)
	}
}

func TestBuildRCloneArgsSkipsWaitWithCache(t *testing.T) {
	mt := &Mount{
		Type: TypeRClone, URL: "https://nas.example.com/dav", MountPoint: "/x",
		RCloneOptions: RCloneOptions{VFSCacheMode: "writes", WriteWait: "1s", ReadWait: "20ms"},
	}
	args, err := buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "--vfs-write-wait") || strings.Contains(joined, "--vfs-read-wait") {
		t.Errorf("磁盘缓存模式下不应输出 wait 参数: %s", joined)
	}
}

func TestBuildRCloneArgsRepeatableAndNegative(t *testing.T) {
	mt := &Mount{
		Type: TypeRClone, URL: "https://nas.example.com/dav", MountPoint: "/x",
		RCloneOptions: RCloneOptions{
			UID: "1000", Retries: 3, ExtraArgs: `--fuse-flag=a=1 --fuse-flag=b=2 --uid 2000 --retries -1`,
		},
	}
	args, err := buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--fuse-flag=a=1 --fuse-flag=b=2") {
		t.Errorf("可重复参数被错误去重: %s", joined)
	}
	if strings.Contains(joined, "--uid 2000") || strings.Contains(joined, " 2000 ") {
		t.Errorf("重复 uid 应被去掉: %s", joined)
	}
	if strings.Contains(joined, "-1") {
		t.Errorf("重复 retries 的值 -1 应被一起跳过: %s", joined)
	}
}

func TestValidateRCloneVendors(t *testing.T) {
	for _, v := range []string{"", "other", "nextcloud", "owncloud", "sharepoint", "sharepoint-ntlm", "fastmail", "rclone"} {
		mt := &Mount{Type: TypeRClone, URL: "https://nas.example.com/dav", MountPoint: filepath.Join(t.TempDir(), "mnt")}
		mt.Vendor = v
		if err := validateRClone(mt); err != nil {
			t.Errorf("厂商 %q 应被接受: %v", v, err)
		}
	}
	mt := &Mount{Type: TypeRClone, URL: "https://nas.example.com/dav", MountPoint: filepath.Join(t.TempDir(), "mnt"), RCloneOptions: RCloneOptions{Vendor: "unknown"}}
	if err := validateRClone(mt); err == nil {
		t.Error("未知厂商应被拒绝")
	}
}

func TestRCloneExtendedOptions(t *testing.T) {
	mt := &Mount{
		Type:       TypeRClone,
		URL:        "https://nas.example.com/dav",
		MountPoint: "/alist",
		RCloneOptions: RCloneOptions{
			Vendor:           "nextcloud",
			RootPath:         "/remote.php/dav/files/user",
			BearerToken:      "token123",
			Headers:          "X-Test,1",
			VFSCacheMaxAge:   "3600s",
			VFSCacheMinFree:  "1G",
			ReadChunkSize:    "128M",
			ReadChunkStreams: "4",
			AsyncRead:        "false",
			UID:              "1000",
			GID:              "1000",
			DirPerms:         "0777",
			FilePerms:        "0666",
			MaxReadahead:     "128K",
			AllowNonEmpty:    true,
			AllowRoot:        true,
			WritebackCache:   true,
			DirectIO:         true,
			CaseInsensitive:  true,
			NoChecksum:       true,
			NoSeek:           true,
			NoModTime:        true,
		},
	}
	args, err := buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"gately_test:remote.php/dav/files/user", "--vfs-cache-max-age 3600s", "--vfs-cache-min-free-space 1G",
		"--vfs-read-chunk-size 128M", "--vfs-read-chunk-streams 4", "--async-read=false",
		"--uid 1000", "--gid 1000", "--dir-perms 0777", "--file-perms 0666", "--max-read-ahead 128K",
		"--allow-non-empty", "--allow-root", "--write-back-cache", "--direct-io",
		"--mount-case-insensitive=true", "--no-checksum", "--no-seek", "--no-modtime",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("命令行缺少 %q: %s", want, joined)
		}
	}
	confPath := filepath.Join(t.TempDir(), "rclone.conf")
	if err := writeRCloneConfig(confPath, "gately_test", mt); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"vendor = nextcloud", "bearer_token = token123", "headers = X-Test,1",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("配置文件缺少 %q: %s", want, raw)
		}
	}
}

func TestRCloneDeviceName(t *testing.T) {
	mt := &Mount{
		Type:          TypeRClone,
		MountPoint:    "/alist/",
		RCloneOptions: RCloneOptions{},
	}
	args, err := buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--devname=alist") || !strings.Contains(joined, "--volname=alist") {
		t.Errorf("默认应使用挂载点名作为文件系统名: %s", joined)
	}

	// 显式设置时优先使用 DevName，volname 独立
	mt.DevName = "gately-drive"
	mt.VolName = "GatelyDrive"
	args, err = buildRCloneArgs(mt, "", "gately_test")
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "--devname=gately-drive") || !strings.Contains(joined, "--volname=GatelyDrive") {
		t.Errorf("显式名称应优先: %s", joined)
	}
}

func TestRCloneEnvNames(t *testing.T) {
	mt := &Mount{
		Type: TypeRClone,
		RCloneOptions: RCloneOptions{
			ChunkSize:  "64M",
			UnixSocket: "/tmp/rclone.sock",
		},
		SkipVerify: true,
	}
	envList, err := rcloneEnv(mt, "/tmp/rclone.conf")
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Join(envList, "\n")
	for _, want := range []string{
		"RCLONE_CONFIG=/tmp/rclone.conf",
		"RCLONE_UNIX_SOCKET=/tmp/rclone.sock",
		"RCLONE_NO_CHECK_CERTIFICATE=true",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("环境变量缺少 %q: %s", want, env)
		}
	}
	confPath := filepath.Join(t.TempDir(), "rclone.conf")
	if err := writeRCloneConfig(confPath, "gately_test", mt); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "nextcloud_chunk_size = 64M") {
		t.Errorf("配置文件缺少分块大小: %s", raw)
	}
	for _, bad := range []string{"RCLONE_WEBDAV_CHUNK_SIZE", "RCLONE_WEBDAV_NO_CHECK_CERT"} {
		if strings.Contains(env, bad) {
			t.Errorf("环境变量不应包含已废弃的 %q: %s", bad, env)
		}
	}
}

func TestRCloneObscure(t *testing.T) {
	obscured, err := rcloneObscure("plainpass")
	if err != nil {
		t.Fatal(err)
	}
	// 与 rclone 官方实现互操作：解密后应还原明文
	decoded, err := base64.RawURLEncoding.DecodeString(obscured)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != aes.BlockSize+len("plainpass") {
		t.Fatalf("密文长度错误: %d", len(decoded))
	}
	block, err := aes.NewCipher(rcloneObscureKey)
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, len("plainpass"))
	cipher.NewCTR(block, decoded[:aes.BlockSize]).XORKeyStream(plain, decoded[aes.BlockSize:])
	if string(plain) != "plainpass" {
		t.Fatalf("解密结果 %q 不是原文", plain)
	}
}

func TestRCloneReadinessError(t *testing.T) {
	cases := []struct {
		state proc.State
		want  string
	}{
		{proc.State{Error: "启动失败"}, "启动失败"},
		{proc.State{LastExit: "exit status 1"}, "exit status 1"},
		{proc.State{LastExit: "正常退出"}, ""},
		{proc.State{}, ""},
	}
	for _, c := range cases {
		if got := rcloneReadinessError(c.state); got != c.want {
			t.Errorf("rcloneReadinessError(%+v) = %q, want %q", c.state, got, c.want)
		}
	}
}

func TestRCloneVisibleLastExit(t *testing.T) {
	const stale = "openat .: transport endpoint is not connected"
	cases := []struct {
		name    string
		state   proc.State
		mounted bool
		want    string
	}{
		{"running hides previous failure", proc.State{Running: true, LastExit: stale}, false, ""},
		{"mounted hides previous failure", proc.State{LastExit: stale}, true, ""},
		{"stopped keeps failure", proc.State{LastExit: stale}, false, stale},
		{"normal exit hidden", proc.State{LastExit: "正常退出"}, false, ""},
	}
	for _, c := range cases {
		if got := rcloneVisibleLastExit(c.state, c.mounted); got != c.want {
			t.Errorf("%s: rcloneVisibleLastExit() = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRCloneGenerationView(t *testing.T) {
	m := New()
	mt := &Mount{Key: "k", Name: "n", Type: TypeRClone, MountPoint: filepath.Join(t.TempDir(), "mnt")}
	m.markRCloneWant("k")
	m.markRCloneApplied("k", 1)
	v := m.viewLocked(mt).(*mountView)
	if v.RClone.Generation != 1 || v.RClone.AppliedGeneration != 1 {
		t.Fatalf("初始代次应一致: %+v", v.RClone)
	}
	m.markRCloneWant("k")
	v = m.viewLocked(mt).(*mountView)
	if v.RClone.Generation != 2 || v.RClone.AppliedGeneration != 1 {
		t.Fatalf("配置变更后 want 应先于 applied: %+v", v.RClone)
	}
	m.markRCloneApplied("k", 2)
	v = m.viewLocked(mt).(*mountView)
	if v.RClone.Generation != 2 || v.RClone.AppliedGeneration != 2 {
		t.Fatalf("同步完成后代次应一致: %+v", v.RClone)
	}
}

func TestRCloneViewMasksSecrets(t *testing.T) {
	m := &Module{}
	mt := &Mount{
		Key: "k1", Name: "test", Type: TypeRClone, Password: "pw",
		RCloneOptions: RCloneOptions{
			BearerToken: "token", BearerTokenCommand: "cmd", Headers: "Authorization: Bearer x",
		},
	}
	v, ok := m.viewLocked(mt).(*mountView)
	if !ok {
		t.Fatal("rclone 挂载应返回带运行状态的视图")
	}
	for name, got := range map[string]string{
		"password": v.Password, "bearerToken": v.BearerToken,
		"bearerTokenCommand": v.BearerTokenCommand, "headers": v.Headers,
	} {
		if got != crud.SecretMask {
			t.Errorf("%s 未脱敏: %q", name, got)
		}
	}
}

func TestRCloneCacheDir(t *testing.T) {
	m := &Module{}
	want := filepath.Join(os.TempDir(), "gately-rclone")
	if got := m.rcloneCacheDir("key1"); got != want {
		t.Fatalf("默认缓存目录 = %q, want %q", got, want)
	}
	if got := m.rcloneCacheDir("key2"); got != want {
		t.Fatalf("所有挂载应共用缓存根目录，得到 %q", got)
	}
	root := filepath.Join(t.TempDir(), "rclone-cache")
	m.cfg.Install.CacheDir = root
	for _, key := range []string{"key1", "../evil", "a/b"} {
		if got := m.rcloneCacheDir(key); got != root {
			t.Errorf("缓存 key %q 不应改变根目录: %s", key, got)
		}
	}
}

func TestPrepareRCloneCacheDirs(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "Lpx23645GwHT3qXb")
	for _, sub := range []string{"vfs", "vfsMeta"} {
		if err := os.MkdirAll(filepath.Join(legacy, sub, "webdav{8wSZa}"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, sub, "webdav{Old}"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := prepareRCloneCacheDirs(root); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"vfs", "vfsMeta"} {
		if st, err := os.Stat(filepath.Join(root, sub)); err != nil || !st.IsDir() {
			t.Errorf("应创建 %s 目录: %v", sub, err)
		}
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("旧随机目录应被清理: %v", err)
	}
}

func TestRemoveRCloneCache(t *testing.T) {
	root := t.TempDir()
	for _, sub := range []string{"vfs", "vfsMeta"} {
		for _, remote := range []string{"gately_xlist", "gately_other"} {
			dir := filepath.Join(root, sub, remote)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "blob"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	removeRCloneCache(root, "../outside")
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("非法 remote 名不应删除目录: %v", err)
	}
	removeRCloneCache(root, "gately_xlist")
	for _, sub := range []string{"vfs", "vfsMeta"} {
		if _, err := os.Stat(filepath.Join(root, sub, "gately_xlist")); !os.IsNotExist(err) {
			t.Errorf("缓存目录应被清理: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, sub, "gately_other")); err != nil {
			t.Errorf("其它挂载的缓存不应被清理: %v", err)
		}
	}
}

func TestRCloneRemoteName(t *testing.T) {
	mounts := []Mount{{Key: "k1", Name: "我的网盘"}, {Key: "k2", Name: "备份盘"}}
	if got := rcloneRemoteName(&mounts[0], mounts); got != "gately_我的网盘" {
		t.Fatalf("remote 名 = %q", got)
	}
	mounts[1].Name = "我的网盘"
	got := rcloneRemoteName(&mounts[1], mounts)
	if got != "gately_我的网盘_k2" {
		t.Fatalf("同名挂载 remote 名 = %q", got)
	}
}

func TestValidateRCloneCacheDir(t *testing.T) {
	if err := validateRCloneCacheDir("relative/cache"); err == nil {
		t.Fatal("相对路径应被拒绝")
	}
	dir := filepath.Join(t.TempDir(), "cache")
	if err := validateRCloneCacheDir(dir); err != nil {
		t.Fatalf("合法绝对路径被拒绝: %v", err)
	}
	cfgDir := filepath.Join(t.TempDir(), "gately")
	fsperm.Protect(cfgDir)
	for _, p := range []string{cfgDir, filepath.Join(cfgDir, "cache", "rclone")} {
		if err := validateRCloneCacheDir(p); err == nil {
			t.Fatalf("配置目录内的路径 %q 应被拒绝", p)
		}
	}
}

func TestIsWinDriveRoot(t *testing.T) {
	for p, want := range map[string]bool{
		`X:\`: true, `X:/`: true, `X:`: false,
		`C:\mount`: false, `/x`: false, ``: false,
	} {
		if got := isWinDriveRoot(p); got != want {
			t.Errorf("isWinDriveRoot(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestValidateRCloneMountPoint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	mt := &Mount{
		Name:       "远程 WebDAV",
		Type:       TypeRClone,
		URL:        "https://nas.example.com/dav",
		MountPoint: dir,
		RCloneOptions: RCloneOptions{
			VFSCacheMode: "MINIMAL",
		},
	}
	if err := mt.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("挂载目录应自动创建: %v", err)
	}
	if mt.VFSCacheMode != "minimal" {
		t.Fatalf("缓存模式应规范化为小写，得到 %q", mt.VFSCacheMode)
	}

	bad := *mt
	bad.MountPoint = "relative/x"
	if err := bad.Validate(); err == nil {
		t.Fatal("相对挂载点应被拒绝")
	}
	bad = *mt
	bad.VFSCacheMode = "unknown"
	if err := bad.Validate(); err == nil {
		t.Fatal("未知缓存模式应被拒绝")
	}
	bad = *mt
	bad.ExtraArgs = `"unclosed`
	if err := bad.Validate(); err == nil {
		t.Fatal("未闭合的手工参数应被拒绝")
	}
	bad = *mt
	bad.Vendor = "unknown"
	if err := bad.Validate(); err == nil {
		t.Fatal("未知厂商应被拒绝")
	}
	bad = *mt
	bad.ReadChunkStreams = "abc"
	if err := bad.Validate(); err == nil {
		t.Fatal("非整数并发块数应被拒绝")
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"umask", "099"},
		{"dirPerms", "08x"},
		{"filePerms", "999"},
	} {
		bad = *mt
		bad.Umask, bad.DirPerms, bad.FilePerms = "022", "0777", "0666"
		switch field.name {
		case "umask":
			bad.Umask = field.value
		case "dirPerms":
			bad.DirPerms = field.value
		case "filePerms":
			bad.FilePerms = field.value
		}
		if err := bad.Validate(); err == nil {
			t.Fatalf("非八进制%s应被拒绝", field.name)
		}
	}
}
