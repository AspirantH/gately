package storagecrypto

import (
	"errors"
	"os"
	"testing"
)

func TestMasterKeyAndEncryptDecrypt(t *testing.T) {
	key, meta, err := NewMasterKey("a-strong-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyKey(key, meta); err != nil {
		t.Fatalf("VerifyKey: %v", err)
	}
	if _, err := VerifyMasterKey("wrong-password", meta); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password error = %v, want ErrWrongPassword", err)
	}
	key2, err := VerifyMasterKey("a-strong-password", meta)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := Encrypt(key2, "webdav-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !IsEncrypted(enc) || enc == "webdav-secret" {
		t.Fatalf("password was not encrypted: %q", enc)
	}
	plain, err := Decrypt(key2, enc)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "webdav-secret" {
		t.Fatalf("decrypted password = %q", plain)
	}
	if plain, err := Decrypt(key2, "plain-password"); err != nil || plain != "plain-password" {
		t.Fatalf("plaintext pass-through failed: %q, %v", plain, err)
	}
	ob, err := Obfuscate("another-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !IsObfuscated(ob) || !IsProtected(ob) || ob == "another-secret" {
		t.Fatalf("password was not obscured: %q", ob)
	}
	plain, err = Reveal(ob)
	if err != nil || plain != "another-secret" {
		t.Fatalf("reveal failed: %q, %v", plain, err)
	}
}

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	key, _, err := NewMasterKey("a-strong-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveKey(dir, key); err != nil {
		t.Fatal(err)
	}
	got, err := LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(key) {
		t.Fatal("loaded key mismatch")
	}
	if err := RemoveKey(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(KeyPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("key file still exists: %v", err)
	}
}
