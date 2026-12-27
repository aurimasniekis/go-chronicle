package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// log collects what a command writes while the test reads it.
type log struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// password gives a command its password on standard input.
func password(t *testing.T, pw string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(pw + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	stdin := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = stdin; _ = r.Close() })
}

// The commands of the binary do their work on a new data directory and on a
// database from the last release.
func TestCommands(t *testing.T) {
	released, err := os.ReadFile(filepath.Join("..", "..", "internal", "apptest", "testdata", "v0.2.1.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for name, database := range map[string]string{"first start": "", "upgraded database": string(released)} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CHRONICLE_DATA_DIR", dir)
			t.Setenv("CHRONICLE_HTTP_LISTEN", "127.0.0.1:0")
			t.Setenv("CHRONICLE_BOOTSTRAP_PASSWORD", "correct horse battery staple")
			t.Setenv("CHRONICLE_SECRETS_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte("fixture-only-key-not-a-secret!!!")))
			path := filepath.Join(dir, "chronicle.db")
			if database != "" {
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(t.Context(), database); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			run := func(command func(context.Context, []string, io.Writer, io.Writer) error, args ...string) string {
				t.Helper()
				var out, errs log
				if err := command(t.Context(), args, &out, &errs); err != nil {
					t.Fatalf("%v: %s", err, errs.String())
				}
				return out.String()
			}

			// serve starts, creating the first administrator where there is
			// none, and stops.
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			var serving log
			done := make(chan error, 1)
			go func() { done <- serve(ctx, nil, io.Discard, &serving) }()
			for deadline := time.Now().Add(30 * time.Second); !strings.Contains(serving.String(), "chronicle is ready"); time.Sleep(10 * time.Millisecond) {
				if len(done) > 0 || time.Now().After(deadline) {
					t.Fatalf("serve: not ready: %s", serving.String())
				}
			}
			stop()
			if err := <-done; err != nil {
				t.Fatalf("serve: %v: %s", err, serving.String())
			}
			if first := strings.Contains(serving.String(), "created the first administrator"); first != (database == "") {
				t.Errorf("first administrator created: %v: %s", first, serving.String())
			}

			password(t, "another long password")
			if out := run(createAdmin, "-username", "second"); !strings.Contains(out, "created administrator second") {
				t.Errorf("create-admin: %s", out)
			}
			if out := run(backup); !strings.Contains(out, "backups") {
				t.Errorf("backup: %s", out)
			}
			if out := run(openapi); !strings.Contains(out, "openapi:") {
				t.Errorf("openapi: %.100s", out)
			}
			if out := run(printConfig); out == "" {
				t.Error("config: nothing printed")
			}
		})
	}
}
