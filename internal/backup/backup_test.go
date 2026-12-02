package backup

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 体积很小的压缩包解压后可能占用大量内存：总大小超过上限时必须拒绝。
func TestParseRejectsZipBomb(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	filler := []byte("1" + strings.Repeat(" ", 30<<20))
	for i := 0; i < 5; i++ {
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("f%d.json", i), Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(filler); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if buf.Len() > 1<<20 {
		t.Fatalf("测试压缩包过大: %d", buf.Len())
	}
	if _, err := Parse(buf.Bytes(), ""); err == nil {
		t.Fatal("解压后总大小超过上限的备份应被拒绝")
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRoundTripPlainAndEncrypted(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.json": `{"x":1}`, "b.json": `{"y":2}`, "note.txt": "ignored"})
	for _, pass := range []string{"", "s3cret"} {
		data, err := Build(dir, pass, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if IsEncrypted(data) != (pass != "") {
			t.Fatalf("加密标记不符 pass=%q", pass)
		}
		files, err := Parse(data, pass)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 2 || string(files["a.json"]) != `{"x":1}` {
			t.Fatalf("还原内容不符: %v", files)
		}
	}
}

// rclone 挂载配置存于配置目录顶层 storage.json，备份必须原样保留全部字段。
func TestRoundTripRCloneStorageConfig(t *testing.T) {
	dir := t.TempDir()
	storage := `{
  "mounts": [{
    "key": "k1", "name": "alist", "group": "", "type": "rclone", "remark": "",
    "enable": true, "readOnly": false, "path": "", "url": "https://10.0.0.1:8888/dav",
    "username": "root", "password": "pw", "skipVerify": true,
    "mountPoint": "/alist", "vendor": "other", "rootPath": "remote.php/dav",
    "bearerToken": "token", "encoding": "Slash", "headers": "X-Test: 1",
    "pacerMinSleep": "10ms", "chunkSize": "10485760", "unixSocket": "",
    "vfsCacheMode": "writes", "vfsCacheMaxSize": "-1", "vfsCacheMaxAge": "3600s",
    "vfsCacheMinFree": "-1", "dirCacheTime": "100s", "pollInterval": "20s",
    "readChunkSize": "128M", "readChunkSizeMax": "-1", "readChunkStreams": "2",
    "readAhead": "1M", "writeBack": "5s", "vfsUsedIsSize": true, "vfsLinks": true,
    "uid": "0", "gid": "0", "umask": "022", "dirPerms": "0777", "filePerms": "0666",
    "allowOther": true, "allowNonEmpty": true, "allowRoot": false,
    "defaultPermissions": false, "writebackCache": true, "directIO": true,
    "asyncRead": "false", "debugFUSE": false, "caseInsensitive": false,
    "maxReadahead": "128K", "volName": "alist", "devName": "alist",
    "timeout": "1m", "attrTimeout": "1s", "retries": 3, "noChecksum": true,
    "noSeek": true, "noModTime": true, "extraArgs": "--bwlimit 1M"
  }],
  "install": {"binary": "/usr/bin/rclone", "proxy": "http://proxy:7890"}
}`
	writeFiles(t, dir, map[string]string{"storage.json": storage, "gately.json": `{}`})
	data, err := Build(dir, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	files, err := Parse(data, "")
	if err != nil {
		t.Fatal(err)
	}
	if string(files["storage.json"]) != storage {
		t.Fatalf("rclone 配置应原样备份:\n%s", files["storage.json"])
	}
	for _, field := range []string{`"type": "rclone"`, `"mountPoint": "/alist"`, `"bearerToken": "token"`,
		`"vfsCacheMode": "writes"`, `"allowOther": true`, `"extraArgs": "--bwlimit 1M"`,
		`"binary": "/usr/bin/rclone"`, `"proxy": "http://proxy:7890"`} {
		if !bytes.Contains(files["storage.json"], []byte(field)) {
			t.Errorf("备份缺少 rclone 字段 %q", field)
		}
	}
}

func TestEncryptedErrors(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.json": `{}`})
	data, _ := Build(dir, "right", time.Now())
	if _, err := Parse(data, ""); !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("缺少口令应返回 ErrPasswordRequired: %v", err)
	}
	if _, err := Parse(data, "wrong"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("错误口令应返回 ErrBadPassword: %v", err)
	}
	data[len(data)-1] ^= 0xff
	if _, err := Parse(data, "right"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("篡改后应校验失败: %v", err)
	}
}

func TestParseRejectsBadJSONAndNested(t *testing.T) {
	zipped, _ := Zip(map[string][]byte{"a.json": []byte("not json")}, time.Now())
	if _, err := Parse(zipped, ""); err == nil {
		t.Fatal("非法 JSON 应被拒绝")
	}
	zipped, _ = Zip(map[string][]byte{"sub/a.json": []byte("{}"), ".hidden.json": []byte("{}"), "ok.json": []byte("{}")}, time.Now())
	files, err := Parse(zipped, "")
	if err != nil || len(files) != 1 || files["ok.json"] == nil {
		t.Fatalf("应只保留根目录非隐藏文件: %v %v", files, err)
	}
}

func TestPick(t *testing.T) {
	names := []string{
		"gately-backup-20260101-000000.zip",
		"gately-backup-20260103-000000.zip.enc",
		"gately-backup-20260102-000000.zip",
		"other.zip",
		"gately-backup-20251231-000000.zip",
	}
	got := Pick(names, 2)
	want := map[string]bool{"gately-backup-20260101-000000.zip": true, "gately-backup-20251231-000000.zip": true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Fatalf("应删除最旧的两个: %v", got)
	}
	if Pick(names, 0) != nil || Pick(names, 10) != nil {
		t.Fatal("keep=0 或数量不足不应删除")
	}
}
