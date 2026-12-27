package store_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/storetest"
)

// A write is stored only when its context says whose it is.
func TestWritesNameACaller(t *testing.T) {
	st := storetest.Open(t)
	var unnamed []string
	st.Unnamed = func(change string) { unnamed = append(unnamed, change) }
	const insert = `INSERT INTO mcp_requests (at, client_id, tool, outcome) VALUES (1, 'c', 'list_events', 'ok')`
	ran := false
	err := st.Tx(t.Context(), "test.tx", func(*sqlitedb.Tx) error { ran = true; return nil })
	if !errors.Is(err, store.ErrUnnamed) || store.IsRefused(err) || ran {
		t.Errorf("Tx: %v, ran %v", err, ran)
	}
	if err := st.Exec(t.Context(), "test.exec", insert); !errors.Is(err, store.ErrUnnamed) {
		t.Errorf("Exec: %v", err)
	}
	if !slices.Equal(unnamed, []string{"test.tx", "test.exec"}) {
		t.Errorf("reported: %v", unnamed)
	}
	for name, mark := range map[string]func(context.Context) context.Context{"own work": store.OwnWork, "sign-in": store.ForSignIn} {
		if err := st.Exec(mark(t.Context()), "test.exec", insert); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	var n int
	if err := st.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM mcp_requests`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d rows, %v", n, err)
	}
}

// Writes go through Store.Tx or Store.Exec, which ask whose they are. The
// writer connection is for the schema and for the go-x libraries that take it.
func TestWritesGoThroughTheStore(t *testing.T) {
	direct := regexp.MustCompile(`\bWrite\(\)|\bDB\.Tx\(`)
	// How often each file may take the writer connection.
	allowed := map[string]int{
		"internal/app/app.go":      2, // the outbox relay and the change feed's pruning
		"internal/store/store.go":  4, // the libraries' tables and the migrations
		"internal/store/caller.go": 2, // Tx itself
	}
	root := filepath.Join("..", "..")
	found := map[string]int{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if n := len(direct.FindAll(src, -1)); n > 0 {
				found[filepath.ToSlash(rel)] = n
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for path, n := range found {
		if n != allowed[path] {
			t.Errorf("%s takes the writer connection %d times, want %d: use Store.Tx or Store.Exec", path, n, allowed[path])
		}
	}
}
