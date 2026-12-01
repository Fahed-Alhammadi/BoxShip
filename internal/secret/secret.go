// Package secret seals small secrets at rest (TOTP secrets in M3, registry
// credentials from M4) with AES-256-GCM under a key kept in the data
// directory. The key is generated on first start; back it up with the
// database, or sealed values cannot be opened again.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// KeyFile is the key's file name inside the data directory.
const KeyFile = "secret.key"

const (
	keySize   = 32
	version1  = 0x01
	nonceSize = 12
)

// ErrOpen is returned when a sealed value cannot be opened: tampered,
// sealed under another key, or bound to another context.
var ErrOpen = errors.New("secret: cannot open sealed value")

// Box seals and opens values with one AES-256-GCM key, and computes keyed
// MACs with a subkey derived from it.
type Box struct {
	aead   cipher.AEAD
	macKey []byte
}

// macInfo is the HKDF info that derives the MAC subkey, so the MAC key is
// never the sealing key itself.
const macInfo = "boxship secret.key MAC v1"

// Load reads <dataDir>/secret.key, creating it (32 random bytes, mode 0600)
// when it does not exist. A key file of another size, or one readable or
// writable by group or others, is refused.
func Load(dataDir string) (*Box, error) {
	path := filepath.Join(dataDir, KeyFile)
	key, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createKey(path)
	}
	if err != nil {
		return nil, err
	}
	return New(key)
}

// New returns a Box for a 32-byte key (tests and callers that hold the key).
func New(key []byte) (*Box, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("secret: key must be %d bytes", keySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secret: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret: %w", err)
	}
	macKey, err := hkdf.Key(sha256.New, key, nil, macInfo, keySize)
	if err != nil {
		return nil, fmt.Errorf("secret: derive MAC key: %w", err)
	}
	return &Box{aead: aead, macKey: macKey}, nil
}

func readKey(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("secret: %s has mode %04o; it must be readable by its owner only (chmod 600)", path, fi.Mode().Perm())
	}
	if !fi.Mode().IsRegular() || fi.Size() != keySize {
		return nil, fmt.Errorf("secret: %s must be a %d-byte file", path, keySize)
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("secret: read key: %w", err)
	}
	if len(key) != keySize {
		return nil, fmt.Errorf("secret: %s must be a %d-byte file", path, keySize)
	}
	return key, nil
}

// tempPrefix starts the name of a key being written. A leftover from a
// crash is never read as the key.
const tempPrefix = ".secret.key.tmp-"

// createKey writes a new key to a temporary file, syncs it, and links it
// to path, so path only ever appears complete: a crash leaves at worst a
// stray temporary file, never a short secret.key. When another process
// links its key first, that key is read and used.
func createKey(path string) ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("secret: generate key: %w", err)
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, tempPrefix+"*") // mode 0600
	if err != nil {
		return nil, fmt.Errorf("secret: create key: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(key)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("secret: write key: %w", err)
	}
	// Link fails with EEXIST instead of replacing: two processes starting
	// at once never overwrite each other's key.
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return readKey(path)
		}
		return nil, fmt.Errorf("secret: create key: %w", err)
	}
	syncDir(dir)
	return key, nil
}

// syncDir makes the new directory entry durable (best effort).
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// Seal encrypts plain, bound to context (for example "totp:42", so a value
// copied to another row does not open there). The result is
// 0x01 || nonce(12) || ciphertext+tag.
func (b *Box) Seal(plain, context []byte) []byte {
	out := make([]byte, 1+nonceSize, 1+nonceSize+len(plain)+b.aead.Overhead())
	out[0] = version1
	if _, err := rand.Read(out[1 : 1+nonceSize]); err != nil {
		panic("secret: random nonce: " + err.Error()) // crypto/rand never fails on supported platforms
	}
	return b.aead.Seal(out, out[1:1+nonceSize], plain, context)
}

// Open decrypts a value from Seal with the same context, or returns ErrOpen.
func (b *Box) Open(sealed, context []byte) ([]byte, error) {
	if len(sealed) < 1+nonceSize+b.aead.Overhead() || sealed[0] != version1 {
		return nil, ErrOpen
	}
	plain, err := b.aead.Open(nil, sealed[1:1+nonceSize], sealed[1+nonceSize:], context)
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}

// MAC returns HMAC-SHA256 of data under the MAC subkey (HKDF-SHA256 of the
// key, info macInfo): a value that can be checked again later but not
// recomputed, nor brute-forced from a copied database, without the key.
// Callers put a domain prefix in data (for example "recovery:<id>:").
func (b *Box) MAC(data []byte) []byte {
	m := hmac.New(sha256.New, b.macKey)
	m.Write(data)
	return m.Sum(nil)
}
