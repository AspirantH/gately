// Package storagecrypto protects storage mount passwords in config files.
//
// The master password is never written to the config directory. A derived AES key
// is kept in a non-JSON key file that normal config backups do not include; the
// salt and a verifier are stored in storage.json so a backup can be restored on
// another machine after the user enters the master password.
package storagecrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wangwanjie/gately/internal/fsperm"
	"golang.org/x/crypto/scrypt"
)

const (
	// Prefix marks a master-password encrypted value.
	Prefix = "enc1:"
	// ObfuscatedPrefix marks a value obscured with rclone's fixed-key algorithm.
	ObfuscatedPrefix = "ob1:"
	// KeyFileName is intentionally not a .json file: config backups collect only JSON files.
	KeyFileName = "storage.key"

	saltLen   = 16
	nonceLen  = 12
	keyLen    = 32
	checkText = "gately-storage-password-v1"
)

// rcloneObfuscateKey is the fixed AES-256 key used by rclone obscure.
// It only hides secrets from casual readers; it is not a security boundary.
var rcloneObfuscateKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

var (
	// ErrLocked means the config has encrypted passwords but no usable local key.
	ErrLocked = errors.New("storage passwords are locked; enter the master password")
	// ErrWrongPassword means the entered master password does not match the verifier.
	ErrWrongPassword = errors.New("wrong storage master password")
)

// Meta is stored in storage.json. Salt and verifier are not secret.
type Meta struct {
	Version int    `json:"version"`
	Salt    string `json:"salt"`
	Check   string `json:"check"`
}

// Enabled reports whether password encryption metadata is present.
func Enabled(meta *Meta) bool { return meta != nil && meta.Version == 1 }

// IsEncrypted reports whether value was produced by Encrypt.
func IsEncrypted(value string) bool { return strings.HasPrefix(value, Prefix) }

// IsObfuscated reports whether value was produced by Obfuscate.
func IsObfuscated(value string) bool { return strings.HasPrefix(value, ObfuscatedPrefix) }

// IsProtected reports whether value is either obfuscated or encrypted.
func IsProtected(value string) bool { return IsEncrypted(value) || IsObfuscated(value) }

// Obfuscate hides a password using rclone's fixed-key AES-CTR format.
// It is reversible by anyone who knows the key, so it only prevents plaintext exposure.
func Obfuscate(plaintext string) (string, error) {
	if plaintext == "" || IsProtected(plaintext) {
		return plaintext, nil
	}
	block, err := aes.NewCipher(rcloneObfuscateKey)
	if err != nil {
		return "", err
	}
	buf := make([]byte, aes.BlockSize+len(plaintext))
	if _, err := rand.Read(buf[:aes.BlockSize]); err != nil {
		return "", err
	}
	cipher.NewCTR(block, buf[:aes.BlockSize]).XORKeyStream(buf[aes.BlockSize:], []byte(plaintext))
	return ObfuscatedPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// Reveal reverses Obfuscate. Plaintext values are returned unchanged.
func Reveal(value string) (string, error) {
	if !IsObfuscated(value) {
		return value, nil
	}
	buf, err := decodeB64(strings.TrimPrefix(value, ObfuscatedPrefix))
	if err != nil {
		return "", err
	}
	if len(buf) < aes.BlockSize {
		return "", errors.New("obfuscated password is truncated")
	}
	block, err := aes.NewCipher(rcloneObfuscateKey)
	if err != nil {
		return "", err
	}
	out := buf[aes.BlockSize:]
	cipher.NewCTR(block, buf[:aes.BlockSize]).XORKeyStream(out, out)
	return string(out), nil
}

// Decode restores an obfuscated or encrypted value. key may be nil for obfuscated values.
func Decode(key []byte, value string) (string, error) {
	if IsEncrypted(value) {
		return Decrypt(key, value)
	}
	return Reveal(value)
}

func deriveKey(password string, salt []byte) ([]byte, error) {
	if password == "" {
		return nil, errors.New("master password is empty")
	}
	if len(salt) != saltLen {
		return nil, errors.New("invalid salt length")
	}
	// Same parameters as encrypted config backups: scrypt(N=2^15, r=8, p=1).
	return scrypt.Key([]byte(password), salt, 1<<15, 8, 1, keyLen)
}

func newCheck(key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(checkText))
	return mac.Sum(nil)
}

func decodeB64(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid base64 value: %w", err)
	}
	return b, nil
}

// NewMasterKey creates a key and metadata for a new master password.
func NewMasterKey(password string) ([]byte, *Meta, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	key, err := deriveKey(password, salt)
	if err != nil {
		return nil, nil, err
	}
	return key, &Meta{
		Version: 1,
		Salt:    base64.RawURLEncoding.EncodeToString(salt),
		Check:   base64.RawURLEncoding.EncodeToString(newCheck(key)),
	}, nil
}

// VerifyKey checks a local key against the stored verifier.
func VerifyKey(key []byte, meta *Meta) error {
	if !Enabled(meta) {
		return errors.New("password encryption is not enabled")
	}
	want, err := decodeB64(meta.Check)
	if err != nil {
		return err
	}
	if !hmac.Equal(newCheck(key), want) {
		return ErrWrongPassword
	}
	return nil
}

// VerifyMasterKey derives the key and checks it against the stored verifier.
func VerifyMasterKey(password string, meta *Meta) ([]byte, error) {
	if !Enabled(meta) {
		return nil, errors.New("password encryption is not enabled")
	}
	salt, err := decodeB64(meta.Salt)
	if err != nil {
		return nil, err
	}
	key, err := deriveKey(password, salt)
	if err != nil {
		return nil, err
	}
	if err := VerifyKey(key, meta); err != nil {
		return nil, err
	}
	return key, nil
}

// Encrypt protects a plaintext password with AES-256-GCM and a random nonce.
func Encrypt(key []byte, plaintext string) (string, error) {
	if plaintext == "" || IsEncrypted(plaintext) {
		return plaintext, nil
	}
	if len(key) != keyLen {
		return "", errors.New("invalid encryption key length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return Prefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt restores a value produced by Encrypt. Plaintext values are returned unchanged.
func Decrypt(key []byte, value string) (string, error) {
	if !IsEncrypted(value) {
		return value, nil
	}
	if len(key) != keyLen {
		return "", errors.New("invalid encryption key length")
	}
	blob, err := decodeB64(strings.TrimPrefix(value, Prefix))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(blob) < aead.NonceSize() {
		return "", errors.New("encrypted password is truncated")
	}
	plain, err := aead.Open(nil, blob[:aead.NonceSize()], blob[aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("cannot decrypt stored password")
	}
	return string(plain), nil
}

// KeyPath returns the local key file path for a config directory.
func KeyPath(dir string) string { return filepath.Join(dir, KeyFileName) }

// LoadKey reads the local derived key.
func LoadKey(dir string) ([]byte, error) {
	b, err := os.ReadFile(KeyPath(dir))
	if err != nil {
		return nil, err
	}
	key, err := decodeB64(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, err
	}
	if len(key) != keyLen {
		return nil, errors.New("invalid storage key file")
	}
	return key, nil
}

// SaveKey writes the derived key outside of JSON config backups.
func SaveKey(dir string, key []byte) error {
	if len(key) != keyLen {
		return errors.New("invalid encryption key length")
	}
	data := []byte(base64.RawURLEncoding.EncodeToString(key) + "\n")
	return fsperm.WriteFile(KeyPath(dir), data, 0o600)
}

// RemoveKey drops the local key file, e.g. when restoring a plaintext backup.
func RemoveKey(dir string) error {
	err := os.Remove(KeyPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
