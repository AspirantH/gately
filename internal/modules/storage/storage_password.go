package storage

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/wangwanjie/gately/internal/httpx"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
	"github.com/wangwanjie/gately/internal/storagecrypto"
)

// initPasswords loads the local key and decrypts passwords kept in memory.
// A missing or invalid key does not stop the module: the UI can unlock it later.
func (m *Module) initPasswords() {
	if !storagecrypto.Enabled(m.cfg.PasswordCrypto) {
		_ = storagecrypto.RemoveKey(m.store.Dir())
		return
	}
	key, err := storagecrypto.LoadKey(m.store.Dir())
	if err != nil {
		m.logs.Add(logbuf.LevelWarn, "", "storage passwords are encrypted but no local key is available; unlock with the master password")
		return
	}
	if err := storagecrypto.VerifyKey(key, m.cfg.PasswordCrypto); err != nil {
		m.logs.Add(logbuf.LevelWarn, "", "storage password key does not match the config; unlock with the master password")
		return
	}
	if err := m.decryptPasswordsLocked(key); err != nil {
		m.logs.Add(logbuf.LevelWarn, "", fmt.Sprintf("cannot decrypt some storage passwords: %v", err))
		return
	}
	m.storageKey = key
}

// decryptPasswordsLocked replaces encrypted values in m.cfg with plaintext for runtime use.
func (m *Module) decryptPasswordsLocked(key []byte) error {
	decrypted := make(map[int]string)
	var first error
	for i := range m.cfg.Mounts {
		p := m.cfg.Mounts[i].Password
		if !storagecrypto.IsEncrypted(p) {
			continue
		}
		plain, err := storagecrypto.Decrypt(key, p)
		if err != nil {
			if first == nil {
				first = fmt.Errorf("mount %s: %w", m.cfg.Mounts[i].Name, err)
			}
			continue
		}
		decrypted[i] = plain
	}
	if first != nil {
		return first
	}
	for i, plain := range decrypted {
		m.cfg.Mounts[i].Password = plain
	}
	return nil
}

// saveConfig writes storage.json, encrypting passwords on disk when enabled.
func (m *Module) saveConfig() error {
	if !storagecrypto.Enabled(m.cfg.PasswordCrypto) {
		return m.store.Save(ID, m.cfg)
	}
	if len(m.storageKey) == 0 {
		return storagecrypto.ErrLocked
	}
	cfg := m.cfg
	cfg.Mounts = append([]Mount(nil), m.cfg.Mounts...)
	for i := range cfg.Mounts {
		p := cfg.Mounts[i].Password
		if p == "" || storagecrypto.IsEncrypted(p) {
			continue
		}
		enc, err := storagecrypto.Encrypt(m.storageKey, p)
		if err != nil {
			return err
		}
		cfg.Mounts[i].Password = enc
	}
	return m.store.Save(ID, cfg)
}

// registerPasswordRoutes exposes master-password setup and recovery.
func (m *Module) registerPasswordRoutes(r module.Router) {
	r.HandleFunc("GET /password", func(w http.ResponseWriter, _ *http.Request) {
		httpx.OK(w, map[string]bool{
			"enabled":  storagecrypto.Enabled(m.cfg.PasswordCrypto),
			"unlocked": len(m.storageKey) > 0,
		})
	})
	r.HandleFunc("POST /password", m.handleSetPassword)
	r.HandleFunc("POST /password/unlock", m.handleUnlockPassword)
}

func (m *Module) handleSetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := httpx.ReadJSON(r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "%v", err)
		return
	}
	if len([]rune(body.Password)) < 8 {
		httpx.Error(w, http.StatusBadRequest, "master password must be at least 8 characters")
		return
	}
	key, meta, err := storagecrypto.NewMasterKey(body.Password)
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "%v", err)
		return
	}
	m.mu.Lock()
	oldKey, oldMeta := m.storageKey, m.cfg.PasswordCrypto
	if storagecrypto.Enabled(oldMeta) && len(oldKey) == 0 {
		m.mu.Unlock()
		httpx.Error(w, http.StatusConflict, "unlock the current master password before changing it")
		return
	}
	if err := storagecrypto.SaveKey(m.store.Dir(), key); err != nil {
		m.mu.Unlock()
		httpx.Error(w, http.StatusInternalServerError, "%v", err)
		return
	}
	m.storageKey, m.cfg.PasswordCrypto = key, meta
	if err := m.saveConfig(); err != nil {
		m.storageKey, m.cfg.PasswordCrypto = oldKey, oldMeta
		if len(oldKey) > 0 {
			_ = storagecrypto.SaveKey(m.store.Dir(), oldKey)
		} else {
			_ = storagecrypto.RemoveKey(m.store.Dir())
		}
		m.mu.Unlock()
		httpx.Error(w, http.StatusInternalServerError, "%v", err)
		return
	}
	enabled := make([]string, 0)
	for i := range m.cfg.Mounts {
		if m.cfg.Mounts[i].Enable && m.cfg.Mounts[i].Type == TypeRClone {
			enabled = append(enabled, m.cfg.Mounts[i].Key)
		}
	}
	m.mu.Unlock()
	for _, k := range enabled {
		m.markRCloneWant(k)
		go m.syncRClone(k)
	}
	httpx.OK(w, map[string]bool{"enabled": true, "unlocked": true})
}

func (m *Module) handleUnlockPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := httpx.ReadJSON(r, &body); err != nil {
		httpx.Error(w, http.StatusBadRequest, "%v", err)
		return
	}
	m.mu.Lock()
	if !storagecrypto.Enabled(m.cfg.PasswordCrypto) {
		m.mu.Unlock()
		httpx.Error(w, http.StatusBadRequest, "storage password encryption is not enabled")
		return
	}
	key, err := storagecrypto.VerifyMasterKey(body.Password, m.cfg.PasswordCrypto)
	if err != nil {
		m.mu.Unlock()
		status := http.StatusBadRequest
		if errors.Is(err, storagecrypto.ErrWrongPassword) {
			status = http.StatusUnauthorized
		}
		httpx.Error(w, status, "%v", err)
		return
	}
	if err := m.decryptPasswordsLocked(key); err != nil {
		m.mu.Unlock()
		httpx.Error(w, http.StatusInternalServerError, "%v", err)
		return
	}
	if err := storagecrypto.SaveKey(m.store.Dir(), key); err != nil {
		m.mu.Unlock()
		httpx.Error(w, http.StatusInternalServerError, "%v", err)
		return
	}
	m.storageKey = key
	enabled := make([]string, 0)
	for i := range m.cfg.Mounts {
		if m.cfg.Mounts[i].Enable && m.cfg.Mounts[i].Type == TypeRClone {
			enabled = append(enabled, m.cfg.Mounts[i].Key)
		}
	}
	m.mu.Unlock()
	for _, k := range enabled {
		m.markRCloneWant(k)
		go m.syncRClone(k)
	}
	httpx.OK(w, map[string]bool{"enabled": true, "unlocked": true})
}

// passwordLocked returns a clear error when runtime code still sees a ciphertext value.
func passwordLocked(p string) error {
	if strings.HasPrefix(p, storagecrypto.Prefix) {
		return storagecrypto.ErrLocked
	}
	return nil
}
