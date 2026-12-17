// flint-update-sign signs the SHA-256 digest of the final macOS ZIP for Wails.
package main

import (
	"crypto/sha256"
	"errors"
	"io"
	"log"
	"os"

	"flint/internal/extensions/index"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: flint-update-sign ZIP")
	}
	if err := sign(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}

func sign(path string) error {
	key, err := index.ParseSecretKey(os.Getenv("FLINT_MACOS_UPDATE_PRIVATE_KEY"))
	if err != nil {
		return err
	}
	if index.PublicOf(key) != os.Getenv("FLINT_MACOS_UPDATE_PUBLIC_KEY") {
		return errors.New("macOS update signing key does not match the release public key")
	}
	archive, err := os.Open(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, archive); err != nil {
		return err
	}
	return os.WriteFile(path+".sig", index.Sign(key, digest.Sum(nil)), 0644)
}
