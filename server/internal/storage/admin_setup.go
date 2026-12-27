package storage

import (
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	ErrSetupClosed = errors.New("administrator setup closed")
	ErrSetupCode   = errors.New("invalid administrator setup code")
)

const setupPending = `SELECT EXISTS(SELECT 1 FROM settings WHERE key='_admin_setup_pending' AND value='1')
	AND NOT EXISTS(SELECT 1 FROM users)`

// PrepareAdminSetup is called only by serve without a preconfigured administrator.
// Serialize file provisioning with both the CLI and other servers using this DB.
func (s *Store) PrepareAdminSetup() error {
	s.PruneInitialPassword(time.Now())
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pending bool
	if err = tx.QueryRow(setupPending).Scan(&pending); err != nil {
		return err
	}
	if !pending {
		return s.closeAdminSetup(tx)
	}
	if _, err = os.Lstat(filepath.Join(s.Dir, "users.json")); !os.IsNotExist(err) {
		return errors.New("migrate legacy users with the original service before administrator setup")
	}
	if _, err = s.adminSetupCode(true); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.adminSetup.Store(true)
	return nil
}

// AdminSetupPending skips the database probe entirely on initialized servers.
func (s *Store) AdminSetupPending() (bool, error) {
	if !s.adminSetup.Load() {
		return false, nil
	}
	var pending bool
	err := s.QueryRow(setupPending).Scan(&pending)
	if err == nil && !pending {
		s.adminSetup.Store(false)
	}
	return pending, err
}

// CompleteAdminSetup rechecks eligibility under SQLite's immediate writer lock.
// A concurrent setup, migration or explicit bootstrap must never be overwritten.
func (s *Store) CompleteAdminSetup(name, password, code string, requireCode bool) error {
	if !s.adminSetup.Load() {
		return ErrSetupClosed
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pending bool
	if err = tx.QueryRow(setupPending).Scan(&pending); err != nil {
		return err
	}
	if !pending {
		return ErrSetupClosed
	}
	expected, err := s.adminSetupCode(false)
	if os.IsNotExist(err) {
		return ErrSetupClosed
	}
	if err != nil {
		return err
	}
	if requireCode && subtle.ConstantTimeCompare([]byte(expected), []byte(strings.TrimSpace(code))) != 1 {
		return ErrSetupCode
	}
	if _, err = tx.Exec(`INSERT INTO users(username,password_hash,role,created_at,must_change_password)
		VALUES(?,?,'admin',?,0)`, name, HashPassword(password), time.Now().Format(time.DateTime)); err != nil {
		return err
	}
	return s.closeAdminSetup(tx)
}

// closeAdminSetup commits account creation and permanently consumes the marker
// before removing the file. A crash between them cannot reopen setup.
func (s *Store) closeAdminSetup(tx *sql.Tx) error {
	if _, err := tx.Exec("DELETE FROM settings WHERE key='_admin_setup_pending'"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.adminSetup.Store(false)
	path := filepath.Join(s.Dir, "admin_setup_code.txt")
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		os.Remove(path)
	}
	return nil
}

// adminSetupCode never follows an existing link or replaces a malformed code.
func (s *Store) adminSetupCode(create bool) (string, error) {
	path := filepath.Join(s.Dir, "admin_setup_code.txt")
	info, err := os.Lstat(path)
	if create && os.IsNotExist(err) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		code := Token(24)
		_, err = f.WriteString(code + "\n")
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return code, nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return "", errors.New("unsafe administrator setup file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if actual, err := f.Stat(); err != nil || !os.SameFile(info, actual) {
		return "", errors.New("administrator setup file changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 35))
	code := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if _, decodeErr := base64.RawURLEncoding.DecodeString(code); err != nil || len(code) != 32 || decodeErr != nil {
		return "", errors.New("invalid administrator setup file")
	}
	return code, nil
}
