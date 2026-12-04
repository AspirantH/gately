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

func TestSaveConfigWhileMasterPasswordLocked(t *testing.T) {
	st, logs := testStore(t)
	key, meta, err := storagecrypto.NewMasterKey("a-strong-password")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := storagecrypto.Encrypt(key, "oldsecret")
	if err != nil {
		t.Fatal(err)
	}
	cfg := fileConfig{
		Mounts: []Mount{
			{Key: "locked", Name: "locked", Type: TypeRClone, URL: "https://dav.example.com/dav", MountPoint: "/tmp/locked", Password: enc},
			{Key: "plain", Name: "plain", Type: TypeRClone, URL: "https://dav.example.com/dav", MountPoint: "/tmp/plain", Password: "newsecret"},
		},
		PasswordCrypto: meta,
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteRaw(ID, raw); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(module.Env{Store: st, Logs: logs}); err != nil {
		t.Fatal(err)
	}
	if len(m.storageKey) != 0 {
		t.Fatal("expected locked module without a local key")
	}

	m.cfg.Mounts = m.cfg.Mounts[1:]
	if err := m.saveConfig(); err != nil {
		t.Fatalf("save while locked should succeed: %v", err)
	}
	saved := readStorageConfig(t, st)
	if len(saved.Mounts) != 1 || saved.Mounts[0].Key != "plain" {
		t.Fatalf("mount deletion was not persisted while locked: %+v", saved.Mounts)
	}
	if !storagecrypto.IsObfuscated(saved.Mounts[0].Password) {
		t.Fatalf("plaintext password should be obfuscated while locked: %q", saved.Mounts[0].Password)
	}
	if !storagecrypto.Enabled(saved.PasswordCrypto) {
		t.Fatal("password encryption metadata was lost")
	}

	req := httptest.NewRequest("POST", "/api/storage/password/unlock", bytes.NewBufferString(`{"password":"a-strong-password"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.handleUnlockPassword(rec, req)
	if rec.Code != 200 {
		t.Fatalf("unlock failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := m.saveConfig(); err != nil {
		t.Fatal(err)
	}
	saved = readStorageConfig(t, st)
	if !storagecrypto.IsEncrypted(saved.Mounts[0].Password) {
		t.Fatalf("obfuscated password should be upgraded to encryption after unlock: %q", saved.Mounts[0].Password)
	}
	plain, err := storagecrypto.Decrypt(m.storageKey, saved.Mounts[0].Password)
	if err != nil || plain != "newsecret" {
		t.Fatalf("upgraded password cannot be decrypted: %q, %v", plain, err)
	}
}

func readStorageConfig(t *testing.T, st *config.Store) fileConfig {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(st.Dir(), ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg fileConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}
