package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestPutOpenDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	file := []byte("encrypted bytes")
	hash := hashOf(file)

	if err := s.Put(hash, int64(len(file)), bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}

	f, size, err := s.Open(hash)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	f.Close()

	if !bytes.Equal(got, file) || size != int64(len(file)) {
		t.Fatalf("got %q (%d)", got, size)
	}

	if st, _ := s.Stats(); st.Files != 1 || st.Bytes != int64(len(file)) {
		t.Fatalf("stats %+v", st)
	}

	if err := s.Delete(hash); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Open(hash); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("still there: %v", err)
	}
}

// A file that is not the one its hash names, or not of the size given, is
// not kept.
func TestPutRefuses(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	file := []byte("encrypted bytes")
	hash := hashOf(file)

	if err := s.Put(hash, int64(len(file)), bytes.NewReader([]byte("other bytes!!!!"))); !errors.Is(err, ErrHash) {
		t.Fatalf("another file: %v", err)
	}

	if err := s.Put(hash, int64(len(file))-1, bytes.NewReader(file)); !errors.Is(err, ErrSize) {
		t.Fatalf("too large: %v", err)
	}

	if err := s.Put(hash, int64(len(file))+1, bytes.NewReader(file)); !errors.Is(err, ErrSize) {
		t.Fatalf("too small: %v", err)
	}

	if err := s.Put("../../etc/passwd", 1, bytes.NewReader(file)); !errors.Is(err, ErrHash) {
		t.Fatalf("a path: %v", err)
	}

	if list, _ := s.List(); len(list) != 0 {
		t.Fatalf("kept %v", list)
	}

	// Nothing left half written.
	entries, _ := os.ReadDir(filepath.Join(dir, "blobs", hash[:2]))
	if len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

// After a crash: rows without a file and files without a row go.
func TestReconcile(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	a, b := []byte("first"), []byte("second")
	s.Put(hashOf(a), int64(len(a)), bytes.NewReader(a))
	s.Put(hashOf(b), int64(len(b)), bytes.NewReader(b))
	os.Remove(s.path(hashOf(a)))
	stray := filepath.Join(dir, "blobs", "ab", "stray.part")
	os.MkdirAll(filepath.Dir(stray), 0o700)
	os.WriteFile(stray, []byte("x"), 0o600)
	s.Close()

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if list, _ := s.List(); len(list) != 1 || list[0] != hashOf(b) {
		t.Fatalf("list %v", list)
	}

	if _, err := os.Stat(stray); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stray file kept")
	}
}
