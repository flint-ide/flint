package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignZIPDigest(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Flint-macos.zip")
	archive := []byte("final archive bytes")
	if err := os.WriteFile(path, archive, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLINT_MACOS_UPDATE_PRIVATE_KEY", base64.StdEncoding.EncodeToString(key))
	t.Setenv("FLINT_MACOS_UPDATE_PUBLIC_KEY", base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize)))
	if err := sign(path); err == nil {
		t.Fatal("signed with a key that does not match the build key")
	}
	if _, err := os.Stat(path + ".sig"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("signature sidecar after rejected signing: %v", err)
	}

	t.Setenv("FLINT_MACOS_UPDATE_PUBLIC_KEY", base64.StdEncoding.EncodeToString(pub))
	if err := sign(path); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(path + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(archive)
	if !ed25519.Verify(pub, digest[:], sig) {
		t.Fatal("signature did not verify over the SHA-256 digest")
	}
	archive[0] ^= 1
	tampered := sha256.Sum256(archive)
	if ed25519.Verify(pub, tampered[:], sig) {
		t.Fatal("signature accepted an altered archive")
	}
}
