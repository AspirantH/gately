package storage

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wangwanjie/gately/internal/config"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
	"github.com/wangwanjie/gately/internal/storagecrypto"
)

func testStore(t *testing.T) (*config.Store, *logbuf.Buffer) {
	t.Helper()
	st, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st, logbuf.New(20, log.New(os.Stderr, "", 0))
}

func TestPasswordEncryptionRoundTrip(t *testing.T) {
	st, logs := testStore(t)
	if err := st.WriteRaw(ID, []byte(`{"mounts":[{"key":"k","name":"n","type":"rclone","enable":false,"url":"https://dav.example.com/dav","mountPoint":"/tmp/mnt","password":"secret"}]}`)); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logs}); err != nil {
		t.Fatal(err)
	}
	if m.cfg.Mounts[0].Password != "secret" {
		t.Fatalf("plaintext password not loaded: %q", m.cfg.Mounts[0].Password)
	}

	req := httptest.NewRequest("POST", "/api/storage/password", bytes.NewBufferString(`{"password":"a-strong-password"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.handleSetPassword(rec, req)
	if rec.Code != 200 {
		t.Fatalf("set password failed: %d %s", rec.Code, rec.Body.String())
	}

	raw, err := os.ReadFile(filepath.Join(st.Dir(), ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"password":"secret"`) {
		t.Fatalf("plaintext password still in storage.json: %s", raw)
	}
	var cfg fileConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if !storagecrypto.Enabled(cfg.PasswordCrypto) || !storagecrypto.IsEncrypted(cfg.Mounts[0].Password) {
		t.Fatalf("password encryption metadata missing: %+v", cfg)
	}
	if _, err := os.Stat(storagecrypto.KeyPath(st.Dir())); err != nil {
		t.Fatalf("local key file missing: %v", err)
	}

	restored := New()
	if err := restored.Init(module.Env{Store: st, Logs: logs}); err != nil {
		t.Fatal(err)
	}
	if restored.cfg.Mounts[0].Password != "secret" {
		t.Fatalf("password was not restored: %q", restored.cfg.Mounts[0].Password)
	}
}

func TestPasswordObfuscatedByDefault(t *testing.T) {
	st, logs := testStore(t)
	if err := st.WriteRaw(ID, []byte(`{"mounts":[{"key":"k","name":"n","type":"rclone","enable":false,"url":"https://dav.example.com/dav","mountPoint":"/tmp/mnt","password":"secret"}]}`)); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logs}); err != nil {
		t.Fatal(err)
	}
	if m.cfg.Mounts[0].Password != "secret" {
		t.Fatalf("plaintext password not available at runtime: %q", m.cfg.Mounts[0].Password)
	}
	raw, err := os.ReadFile(filepath.Join(st.Dir(), ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"password":"secret"`) {
		t.Fatalf("plaintext password still in storage.json: %s", raw)
	}
	var cfg fileConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.PasswordCrypto != nil || !storagecrypto.IsObfuscated(cfg.Mounts[0].Password) {
		t.Fatalf("default password should be obfuscated without master password: %+v", cfg)
	}

	restored := New()
	if err := restored.Init(module.Env{Store: st, Logs: logs}); err != nil {
		t.Fatal(err)
	}
	if restored.cfg.Mounts[0].Password != "secret" {
		t.Fatalf("obfuscated password was not revealed: %q", restored.cfg.Mounts[0].Password)
	}
}
