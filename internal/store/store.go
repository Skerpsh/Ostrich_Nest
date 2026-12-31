// Package store keeps a nest's copies of encrypted files: each under the
// hex SHA-256 of its bytes in a directory tree, with an index in SQLite.
// A file is written aside, checked against its hash, then renamed, so a
// file in the tree is always complete and the one its name says.
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Skerpsh/Ostrich_Nest/internal/protocol"

	_ "modernc.org/sqlite"
)

// ErrHash is returned when the bytes are not the file their hash names.
var ErrHash = errors.New("the file is not the one its hash names")

// ErrSize is returned when the file is larger or smaller than announced.
var ErrSize = errors.New("the file does not have the size announced")

// Store is a nest's files and their index.
type Store struct {
	dir string
	db  *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS blobs (
  sha256    TEXT PRIMARY KEY,
  size      INTEGER NOT NULL,
  stored_at INTEGER NOT NULL,
  served    INTEGER NOT NULL DEFAULT 0
);
`

// Open opens (or makes) the store in dir. Index rows whose file is gone,
// and files without a row, are removed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "index.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}

	s := &Store{dir: dir, db: db}

	if err := s.reconcile(); err != nil {
		db.Close()
		return nil, err
	}

	return s, nil
}

// Close closes the index.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) path(hash string) string {
	return filepath.Join(s.dir, "blobs", hash[:2], hash)
}

func (s *Store) reconcile() error {
	listed := map[string]bool{}

	hashes, err := s.List()
	if err != nil {
		return err
	}

	for _, hash := range hashes {
		if _, err := os.Stat(s.path(hash)); err != nil {
			if _, err := s.db.Exec("DELETE FROM blobs WHERE sha256 = ?", hash); err != nil {
				return err
			}

			continue
		}

		listed[hash] = true
	}

	return filepath.WalkDir(filepath.Join(s.dir, "blobs"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		if !listed[d.Name()] {
			_ = os.Remove(path)
		}

		return nil
	})
}

// Put stores the file `hash` from r, which must be exactly `size` bytes
// whose SHA-256 is `hash`.
func (s *Store) Put(hash string, size int64, r io.Reader) error {
	if !protocol.IsHash(hash) {
		return ErrHash
	}

	final := s.path(hash)

	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(final), hash+".*.part")
	if err != nil {
		return err
	}

	defer os.Remove(tmp.Name())

	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(r, size+1))

	if cerr := tmp.Close(); err == nil {
		err = cerr
	}

	switch {
	case err != nil:
		return err
	case n != size:
		return ErrSize
	case hex.EncodeToString(sum.Sum(nil)) != hash:
		return ErrHash
	}

	if err := os.Rename(tmp.Name(), final); err != nil {
		return err
	}

	_, err = s.db.Exec(
		"INSERT INTO blobs (sha256, size, stored_at) VALUES (?, ?, ?) ON CONFLICT (sha256) DO NOTHING",
		hash, size, time.Now().Unix(),
	)

	return err
}

// Open returns the file `hash` and its size, or os.ErrNotExist.
func (s *Store) Open(hash string) (*os.File, int64, error) {
	if !protocol.IsHash(hash) {
		return nil, 0, os.ErrNotExist
	}

	var size int64

	if err := s.db.QueryRow("SELECT size FROM blobs WHERE sha256 = ?", hash).Scan(&size); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, os.ErrNotExist
		}

		return nil, 0, err
	}

	f, err := os.Open(s.path(hash))
	return f, size, err
}

// Has reports whether the file is stored.
func (s *Store) Has(hash string) bool {
	var one int
	return s.db.QueryRow("SELECT 1 FROM blobs WHERE sha256 = ?", hash).Scan(&one) == nil
}

// Served counts a download of the file.
func (s *Store) Served(hash string) {
	_, _ = s.db.Exec("UPDATE blobs SET served = served + 1 WHERE sha256 = ?", hash)
}

// Delete removes the file, if it is there.
func (s *Store) Delete(hash string) error {
	if !protocol.IsHash(hash) {
		return nil
	}

	if _, err := s.db.Exec("DELETE FROM blobs WHERE sha256 = ?", hash); err != nil {
		return err
	}

	if err := os.Remove(s.path(hash)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}

// List returns the hashes of all stored files.
func (s *Store) List() ([]string, error) {
	rows, err := s.db.Query("SELECT sha256 FROM blobs ORDER BY sha256")
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	hashes := []string{}

	for rows.Next() {
		var hash string

		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}

		hashes = append(hashes, hash)
	}

	return hashes, rows.Err()
}

// Stats is what the store holds.
type Stats struct {
	Files  int64
	Bytes  int64
	Served int64
}

// Stats returns how many files and bytes are stored, and how many
// downloads they had.
func (s *Store) Stats() (Stats, error) {
	var st Stats
	err := s.db.QueryRow("SELECT COUNT(*), COALESCE(SUM(size), 0), COALESCE(SUM(served), 0) FROM blobs").Scan(&st.Files, &st.Bytes, &st.Served)

	if err != nil {
		return st, fmt.Errorf("reading the index: %w", err)
	}

	return st, nil
}

// Wipe removes every file and the index: the nest left the network.
func (s *Store) Wipe() error {
	if _, err := s.db.Exec("DELETE FROM blobs"); err != nil {
		return err
	}

	return os.RemoveAll(filepath.Join(s.dir, "blobs"))
}
