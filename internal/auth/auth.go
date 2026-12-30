// Package auth hashes passwords, makes access keys, seals secrets and computes rights.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"strings"

	"github.com/williamloree/depozo/internal/store"
	"golang.org/x/crypto/argon2"
)

// slots bounds memory: each argon2 call takes 19 MB.
var slots = make(chan struct{}, 2)

func derive(password string, salt []byte) []byte {
	slots <- struct{}{}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return "argon2id$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(derive(password, salt))
}

// CheckPassword takes the same time for an unknown user (empty stored hash).
func CheckPassword(stored, password string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 3 {
		derive(password, make([]byte, 16))
		return false
	}
	salt, _ := hex.DecodeString(p[1])
	want, _ := hex.DecodeString(p[2])
	return len(want) == 32 && subtle.ConstantTimeCompare(want, derive(password, salt)) == 1
}

// NewKey returns a random key; only its Hash is ever stored.
func NewKey(prefix string) string {
	b := make([]byte, 32)
	rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func Hash(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

type Level int

const (
	None Level = iota
	Read
	Write
	Admin
)

func (l Level) String() string { return [...]string{"none", "read", "write", "admin"}[l] }

// LevelOf is the only place where repository rights are decided.
func LevelOf(db *store.DB, repo store.Repo, u *store.User) Level {
	if u == nil {
		return None
	}
	if u.IsOwner {
		return Admin
	}
	var l Level
	if db.QueryRow("SELECT level FROM access WHERE repo_id = ? AND user_id = ?", repo.ID, u.ID).Scan(&l) != nil || l < Read || l > Admin {
		return None
	}
	return l
}

// Box encrypts repository secrets with the server key.
type Box struct{ gcm cipher.AEAD }

func OpenBox(path string) (*Box, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		rand.Read(key)
		err = os.WriteFile(path, key, 0o600)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	return &Box{gcm}, err
}

func (b *Box) Seal(plain string) []byte {
	nonce := make([]byte, b.gcm.NonceSize())
	rand.Read(nonce)
	return b.gcm.Seal(nonce, nonce, []byte(plain), nil)
}

func (b *Box) Open(sealed []byte) (string, error) {
	n := b.gcm.NonceSize()
	if len(sealed) < n {
		return "", errors.New("sealed value too short")
	}
	p, err := b.gcm.Open(nil, sealed[:n], sealed[n:], nil)
	return string(p), err
}
