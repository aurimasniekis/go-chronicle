package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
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

// A write that names no caller is logged as an error on the store's log, with
// the name of the write and nothing else.
func TestUnnamedWriteIsLogged(t *testing.T) {
	var out bytes.Buffer
	st := storetest.OpenLogged(t, slog.New(slog.NewJSONHandler(&out, nil)))
	st.Unnamed = nil
	const insert = `INSERT INTO mcp_requests (at, client_id, tool, outcome) VALUES (1, 'c', 'list_events', 'ok')`
	out.Reset()
	if err := st.Tx(t.Context(), "test.tx", func(*sqlitedb.Tx) error { return nil }); !errors.Is(err, store.ErrUnnamed) {
		t.Errorf("Tx: %v", err)
	}
	if err := st.Exec(t.Context(), "test.exec", insert); !errors.Is(err, store.ErrUnnamed) {
		t.Errorf("Exec: %v", err)
	}
	if out.Len() == 0 {
		t.Fatal("nothing was logged")
	}
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		records = append(records, rec)
	}
	if len(records) != 2 {
		t.Fatalf("%d log records, want 2: %s", len(records), out.String())
	}
	for i, name := range []string{"test.tx", "test.exec"} {
		rec := records[i]
		if rec["level"] != "ERROR" || rec["msg"] != "write names no caller" || rec["change"] != name || len(rec) != 4 {
			t.Errorf("record %d: %v, want an error for %s with no other data", i, rec, name)
		}
	}
}

// Writes go through Store.Tx or Store.Exec, which ask whose they are. Code
// outside the store reaches the writer connection only where allowed below.
func TestWritesGoThroughTheStore(t *testing.T) {
	root := filepath.Join("..", "..")
	found := map[string]uses{}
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
			if err != nil {
				return err
			}
			u, err := scanUses(path, src)
			if u != (uses{}) {
				found[filepath.ToSlash(rel)] = u
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for path, u := range found {
		if want := allowed[path].uses; u != want {
			t.Errorf("%s reaches the writer connection %+v, allowed %+v (%s): use Store.Tx or Store.Exec, or allow the file with a reason", path, u, want, allowed[path].why)
		}
	}
	for path := range allowed {
		if _, ok := found[path]; !ok {
			t.Errorf("%s is allowed but reaches no writer connection: remove it from the list", path)
		}
	}
}

// Write() counts whatever it is called on; a Write with arguments is another
// method.
func TestScanCountsEveryWriteCall(t *testing.T) {
	u, err := scanUses("x.go", []byte(`package x
func f() {
	_ = database.Write()
	_ = a.b.Write()
	_, _ = buf.Write(nil)
	g(s.Write)
}`))
	if err != nil || u != (uses{calls: 2, values: 1}) {
		t.Errorf("%+v, %v", u, err)
	}
}

// uses counts the ways a file reaches the writer connection.
type uses struct {
	// calls are Write() calls, on anything; values are Write taken as a value
	// of a writer holder, which no file may do.
	calls, values int
	// handouts are DB fields of a store or database handed on or assigned, not
	// only read from; dbTx are DB.Tx calls, which skip the marks.
	handouts, dbTx int
	// sqlOpen counts sql.Open calls.
	sqlOpen int
}

// allowance is the use a file may make of the writer connection, and why.
type allowance struct {
	uses
	why string
}

// writerHolders are the names the code gives a store or a database. A selector
// on one of them can reach the writer connection.
//
//nolint:gochecknoglobals // constant list
var writerHolders = map[string]bool{"Store": true, "st": true, "store": true, "s": true, "db": true, "DB": true}

// allowed lists the files that may reach the writer connection, and why.
//
//nolint:gochecknoglobals // constant list
var allowed = map[string]allowance{
	"internal/store/store.go":     {uses: uses{calls: 4}, why: "the schema: the migrations and the installs of the go-x tables"},
	"internal/store/caller.go":    {uses: uses{handouts: 2, dbTx: 2}, why: "Tx itself, which checks the mark before it commits"},
	"internal/store/backup.go":    {uses: uses{sqlOpen: 2}, why: "read-only connections for the copy of a backup and its check"},
	"internal/app/app.go":         {uses: uses{calls: 2, handouts: 3}, why: "go-x services: the outbox relay, pruning the change feed, sessions, the sign-in throttle and purging expired sessions"},
	"internal/app/sso.go":         {uses: uses{handouts: 1}, why: "the go-x single sign-on state table"},
	"internal/clients/clients.go": {uses: uses{handouts: 1}, why: "the go-x token table of MCP clients"},
	"internal/identity/tokens.go": {uses: uses{handouts: 1}, why: "the go-x token table of API tokens"},
}

// scanUses counts the ways src reaches the writer connection.
func scanUses(path string, src []byte) (uses, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		return uses{}, err
	}
	called := map[*ast.SelectorExpr]bool{}   // the function of a call
	noArgs := map[*ast.SelectorExpr]bool{}   // the function of a call without arguments
	readOnly := map[*ast.SelectorExpr]bool{} // a DB field only read from
	txOn := map[*ast.SelectorExpr]bool{}     // a DB field a Tx is called on
	var u uses
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
				called[sel] = true
				noArgs[sel] = len(n.Args) == 0
				if isName(sel.X, "sql") && sel.Sel.Name == "Open" {
					u.sqlOpen++
				}
			}
		case *ast.SelectorExpr:
			db, ok := n.X.(*ast.SelectorExpr)
			if !ok || db.Sel.Name != "DB" {
				return true
			}
			switch n.Sel.Name {
			case "Read", "Path":
				readOnly[db] = true
			case "Tx":
				txOn[db] = true
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		switch {
		case !ok:
		case sel.Sel.Name == "Write" && noArgs[sel]:
			u.calls++
		case sel.Sel.Name == "Write" && !called[sel] && writerHolders[holder(sel.X)]:
			u.values++
		case sel.Sel.Name == "DB" && !isName(sel.X, "sqlitedb") && !isName(sel.X, "sql") && !readOnly[sel]:
			u.handouts++
			if txOn[sel] {
				u.dbTx++
			}
		}
		return true
	})
	return u, nil
}

// holder is the name of the last part of x: s for s, DB for s.DB.
func holder(x ast.Expr) string {
	switch x := x.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

func isName(x ast.Expr, name string) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == name
}
