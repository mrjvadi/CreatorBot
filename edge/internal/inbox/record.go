package inbox

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Call is one gateway call as it must reach the bot.
type Call struct {
	Host     string      `json:"host"`
	Method   string      `json:"method"`
	URI      string      `json:"uri"` // escaped path and raw query
	Header   http.Header `json:"header"`
	Body     []byte      `json:"body"`
	Received time.Time   `json:"received"`
}

// kept are the headers a signature may need; nothing else is stored.
func kept(h http.Header) http.Header {
	out := http.Header{}
	for name, values := range h {
		l := strings.ToLower(name)
		// Rialit's webhook checks its two against the body.
		if l == "content-type" || l == "user-agent" || l == "authorization" || l == "x-api-key" ||
			l == "x-rialit-event" || l == "x-rialit-delivery" ||
			strings.Contains(l, "signature") || strings.HasPrefix(l, "x-") && strings.HasSuffix(l, "-sig") {
			out[name] = values
		}
	}
	return out
}

// sum identifies a call whatever the moment it came.
func (c Call) sum() [32]byte {
	c.Received = time.Time{}
	raw, _ := json.Marshal(c) // strings, bytes and a map of them always encode
	return sha256.Sum256(raw)
}

// newSealer reads the edge's own key, making it the first time.
func newSealer(path string) (cipher.AEAD, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		key = make([]byte, chacha20poly1305.KeySize)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		err = writeFile(path, key)
	}
	if err != nil {
		return nil, fmt.Errorf("inbox: key: %w", err)
	}
	return chacha20poly1305.NewX(key)
}

func seal(a cipher.AEAD, c Call) ([]byte, error) {
	plain, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return a.Seal(nonce, nonce, plain, nil), nil
}

func open(a cipher.AEAD, raw []byte) (Call, error) {
	var c Call
	if len(raw) < a.NonceSize() {
		return c, errors.New("inbox: a kept call is cut short")
	}
	plain, err := a.Open(nil, raw[:a.NonceSize()], raw[a.NonceSize():], nil)
	if err != nil {
		return c, errors.New("inbox: a kept call cannot be opened")
	}
	return c, json.Unmarshal(plain, &c)
}

// writeFile leaves either the whole file on the disk or none of it.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
