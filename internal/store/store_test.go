package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestDatabaseIsUsedByOneServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Errorf("second server: %v %v", second, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := Open(path)
	if err != nil {
		t.Fatalf("after closing: %v", err)
	}
	_ = third.Close()
}
