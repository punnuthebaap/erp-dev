package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// keygen writes the RS256 keypair the API signs access tokens with.
//
//	go run ./cmd/keygen
//
// This exists instead of an openssl one-liner because openssl is not on PATH on
// Windows, and requiring it would mean every developer on the team needs a
// different setup step depending on their OS. Go already has crypto/rsa.
func main() {
	dir := flag.String("dir", "./secrets", "output directory")
	bits := flag.Int("bits", 2048, "RSA key size")
	force := flag.Bool("force", false, "overwrite existing keys")
	flag.Parse()

	privPath := filepath.Join(*dir, "jwt_private.pem")
	pubPath := filepath.Join(*dir, "jwt_public.pem")

	// Regenerating keys invalidates every access token in circulation, so this
	// is deliberately not something you can do by accident.
	if !*force {
		if _, err := os.Stat(privPath); err == nil {
			fmt.Printf("keys already exist at %s\nre-run with -force to replace them (this signs out every user)\n", *dir)
			return
		}
	}

	if err := os.MkdirAll(*dir, 0o700); err != nil {
		fail("create %s: %v", *dir, err)
	}

	key, err := rsa.GenerateKey(rand.Reader, *bits)
	if err != nil {
		fail("generate key: %v", err)
	}

	privDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		fail("marshal private key: %v", err)
	}
	writePEM(privPath, "PRIVATE KEY", privDER, 0o600)

	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		fail("marshal public key: %v", err)
	}
	writePEM(pubPath, "PUBLIC KEY", pubDER, 0o644)

	fmt.Printf("wrote %s\nwrote %s\n", privPath, pubPath)
	fmt.Println("./secrets is gitignored — never commit these")
}

func writePEM(path, blockType string, der []byte, mode os.FileMode) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		fail("open %s: %v", path, err)
	}
	defer f.Close()

	if err := pem.Encode(f, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		fail("write %s: %v", path, err)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "keygen: "+format+"\n", args...)
	os.Exit(1)
}
