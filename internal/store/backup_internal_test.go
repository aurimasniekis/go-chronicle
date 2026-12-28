package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The check of a copy only reads, so the copy is marked as changed before it.
func TestBackupCopyIsFreshWhenChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chronicle-20260101T000000Z.partial")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * stalePartial)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	checked := false
	err := finishCopy(t.Context(), path, func(context.Context, string) error {
		fi, err := os.Stat(path)
		if err == nil && time.Since(fi.ModTime()) > time.Minute {
			t.Errorf("last changed %s when the check starts", fi.ModTime())
		}
		checked = true
		return err
	})
	if err != nil || !checked {
		t.Fatalf("checked %t: %v", checked, err)
	}
}
