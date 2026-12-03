package storage

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/wangwanjie/gately/internal/httpx"
	"github.com/wangwanjie/gately/internal/logbuf"
	"github.com/wangwanjie/gately/internal/module"
	"github.com/wangwanjie/gately/internal/storagecrypto"
)

// initPasswords decodes protected values for runtime use.
// Obfuscated values need no local key; master-password encrypted values do.
func (m *Module) initPasswords() {
	var key []byte
	if storagecrypto.Enabled(m.cfg.PasswordCrypto) {
		loaded, err := storagecrypto.LoadKey(m.store.Dir())
		if err != nil {
			m.logs.Add(logbuf.LevelWarn, "", "storage passwords are encrypted but no local key is available; unlock with the master password")
		} else if err := storagecrypto.VerifyKey(loaded, m.cfg.PasswordCrypto); err != nil {
			m.logs.Add(logbuf.LevelWarn, "", "storage password key does not match the config; unlock with the master password")
		} else {
			key = loaded
			m.storageKey = key
		}
	} else {
		_ = storagecrypto.RemoveKey(m.store.Dir())
	}
	if err := m.decodePasswordsLocked(key); err != nil {
		m.logs.Add(logbuf.LevelWarn, "", fmt.Sprintf("cannot decode some storage passwords: %v", err))
	}
	// 旧配置里的明文密码在启动时直接改写为默认混淆格式，避免继续以明文落盘。
	if m.passwordsNeedRewrite() && (len(key) > 0 || !m.hasEncryptedPasswords()) {
		if err := m.saveConfig(); err != nil {
			m.logs.Add(logbuf.LevelWarn, "", fmt.Sprintf("cannot rewrite storage passwords: %v", err))
		}
	}
}

// decodePasswordsLocked replaces protected values in m.cfg with plaintext for runtime use.
func (m *Module) decodePasswordsLocked(key []byte) error {
	decoded := make(map[int]string)
	var first error
	for i := range m.cfg.Mounts {
		p := m.cfg.Mounts[i].Password
		if p == "" || !storagecrypto.IsProtected(p) {
			continue
		}
		plain, err := storagecrypto.Decode(key, p)
		if err != nil {
			if first == nil {
				first = fmt.Errorf("mount %s: %w", m.cfg.Mounts[i].Name, err)
			}
			continue
		}
		decoded[i] = plain
	}
	if first != nil {
		return first
	}
	for i, plain := range decoded {
		m.cfg.Mounts[i].Password = plain
	}
	return nil
}

func (m *Module) hasEncryptedPasswords() bool {
	for i := range m.cfg.Mounts {
		if storagecrypto.IsEncrypted(m.cfg.Mounts[i].Password) {
			return true
		}
	}
	return false
}

func (m *Module) passwordsNeedRewrite() bool {
	for i := range m.cfg.Mounts {
		if p := m.cfg.Mounts[i].Password; p != "" && !storagecrypto.IsProtected(p) {
			return true
		}
	}
	return false
}

// saveConfig writes storage.json. Passwords are obscured by default and
// upgraded to master-password encryption when that optional mode is enabled.
func (m *Module) saveConfig() error {
	cfg := m.cfg
	cfg.Mounts = append([]Mount(nil), m.cfg.Mounts...)
	if !storagecrypto.Enabled(m.cfg.PasswordCrypto) {
		for i := range cfg.Mounts {
			p := cfg.Mounts[i].Password
			if p == "" || storagecrypto.IsObfuscated(p) {
				continue
			}
			if storagecrypto.IsEncrypted(p) {
				return storagecrypto.ErrLocked
			}
			ob, err := storagecrypto.Obfuscate(p)
			if err != nil {
				return err
			}
			cfg.Mounts[i].Password = ob
		}
		return m.store.Save(ID, cfg)
	}
	if len(m.storageKey) == 0 {
		return storagecrypto.ErrLocked
	}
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
	if err := m.decodePasswordsLocked(key); err != nil {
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

// passwordLocked returns a clear error when runtime code still sees a protected value.
func passwordLocked(p string) error {
	if storagecrypto.IsProtected(p) {
		return storagecrypto.ErrLocked
	}
	return nil
}
