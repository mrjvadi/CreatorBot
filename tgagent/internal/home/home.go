// Package home manages the per-account data directory: location, permission
// checks, atomic writes and the single-process lock.
package home

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Home is one account's data directory.
type Home struct{ Dir string }

// Resolve picks TGAGENT_HOME or ~/.tgagent.
func Resolve() (Home, error) {
	if d := os.Getenv("TGAGENT_HOME"); d != "" {
		abs, err := filepath.Abs(d)
		if err != nil {
			return Home{}, err
		}
		return Home{Dir: abs}, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return Home{}, fmt.Errorf("cannot find home directory: %w", err)
	}
	return Home{Dir: filepath.Join(u, ".tgagent")}, nil
}

// Path joins a file name onto the directory.
func (h Home) Path(name string) string { return filepath.Join(h.Dir, name) }

// Ensure creates the directory (0700) if missing and refuses a directory that
// group or others can access.
func (h Home) Ensure() error {
	if err := os.MkdirAll(h.Dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", h.Dir, err)
	}
	return h.CheckDir()
}

// CheckDir refuses a directory looser than 0700.
func (h Home) CheckDir() error {
	st, err := os.Stat(h.Dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", h.Dir)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("refusing to run: %s has mode %04o, must be 0700 (run: chmod 700 %q)", h.Dir, st.Mode().Perm(), h.Dir)
	}
	return nil
}

// CheckFile refuses an existing file whose mode has any bit in forbidden set.
// Secret files use forbidden=0o077; the policy file only 0o022.
func CheckFile(path string, forbidden os.FileMode) error {
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode().Perm()&forbidden != 0 {
		return fmt.Errorf("refusing to use %s: mode %04o is too permissive (run: chmod 600 %q)", path, st.Mode().Perm(), path)
	}
	return nil
}

// WriteAtomic writes data to path via a temp file in the same directory, then
// renames it, so readers never see a partial file.
func WriteAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// Lock is an exclusive advisory lock on the data directory.
type Lock struct{ f *os.File }

// ErrLocked means another tgagent process already uses this account.
var ErrLocked = errors.New("another tgagent process is already using this account (data directory is locked)")

// Lock takes the non-blocking exclusive lock. Release it with Close.
func (h Home) Lock() (*Lock, error) {
	f, err := os.OpenFile(h.Path("lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Close releases the lock.
func (l *Lock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	err := l.f.Close()
	l.f = nil
	return err
}
