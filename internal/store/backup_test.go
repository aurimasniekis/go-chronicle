package store_test

import (
	"database/sql"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/keyring"

	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// A copy that cannot be written leaves neither itself nor SQLite's journal
// behind. The file size limit that makes it fail holds for a whole process, so
// the backup runs in one of its own.
func TestBackupThatCannotBeWritten(t *testing.T) {
	if db := os.Getenv("BACKUP_LIMITED_DB"); db != "" {
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 64 << 10, Max: 64 << 10}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Backup(t.Context(), db, os.Getenv("BACKUP_LIMITED_DIR"), 1, time.Now()); err == nil {
			t.Fatal("the backup succeeded beyond the file size limit")
		}
		return
	}
	dbPath := filepath.Join(t.TempDir(), "chronicle.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "CREATE TABLE t (b BLOB); INSERT INTO t VALUES (randomblob(1048576)), (randomblob(1048576))"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBackupThatCannotBeWritten$")
	cmd.Env = append(os.Environ(), "BACKUP_LIMITED_DB="+dbPath, "BACKUP_LIMITED_DIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range left {
		t.Errorf("left behind: %s", f.Name())
	}
}

func TestBackupBesideRunningStore(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chronicle.db")
	kw, err := keyring.NewLocalWrapper(keyring.GenerateKEK())
	if err != nil {
		t.Fatal(err)
	}
	// Open takes the single-writer lock, as serve does.
	st, err := store.Open(t.Context(), dbPath, kw, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Write().ExecContext(t.Context(), "CREATE TABLE backup_probe (n INTEGER)"); err != nil {
		t.Fatal(err)
	}

	// The server keeps writing while the backups are taken.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var writerErr error
	var inserts atomic.Int64
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := st.Write().ExecContext(t.Context(), "INSERT INTO backup_probe VALUES (1)"); err != nil {
					writerErr = err
					return
				}
				inserts.Add(1)
			}
		}
	}()
	defer func() {
		close(stop)
		wg.Wait()
		if writerErr != nil {
			t.Errorf("the writer failed while backups ran: %v", writerErr)
		}
		if inserts.Load() == 0 {
			t.Error("no insert happened while the backups ran")
		}
	}()

	dir := filepath.Join(t.TempDir(), "backups")
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var last string
	for i := range 5 {
		last, err = store.Backup(t.Context(), dbPath, dir, 3, start.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("backup %d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("kept %d files, want 3: %v", len(entries), entries)
	}
	if want := "chronicle-20260102T030409Z.db"; entries[2].Name() != want || filepath.Base(last) != want {
		t.Errorf("newest = %s (returned %s), want %s", entries[2].Name(), last, want)
	}
	if entries[0].Name() != "chronicle-20260102T030407Z.db" {
		t.Errorf("oldest kept = %s", entries[0].Name())
	}

	cp, err := sql.Open("sqlite", "file:"+last+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	var res string
	if err := cp.QueryRow("PRAGMA integrity_check").Scan(&res); err != nil || res != "ok" {
		t.Fatalf("integrity_check = %q, %v", res, err)
	}
	var rows int
	if err := cp.QueryRow("SELECT count(*) FROM backup_probe").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows == 0 {
		t.Error("the copy holds none of the rows written before it")
	}
}

func TestBackupPartialFiles(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chronicle.db")
	kw, _ := keyring.NewLocalWrapper(keyring.GenerateKEK())
	st, err := store.Open(t.Context(), dbPath, kw, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dir := t.TempDir()
	stale := filepath.Join(dir, "chronicle-old.partial")
	fresh := filepath.Join(dir, "chronicle-new.partial")
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := os.Chtimes(stale, now.Add(-3*time.Hour), now.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Backup(t.Context(), dbPath, dir, 3, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("a stale partial file was kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("a recent partial file was removed")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.partial"))
	if len(left) != 1 {
		t.Errorf("partial files left behind: %v", left)
	}
}

func TestBackupSameSecond(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chronicle.db")
	openProbeStore(t, dbPath)
	dir := t.TempDir()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	// Several runs for each of several seconds: exactly one of each reports
	// success, and nothing is left over.
	for round := range 5 {
		var wg sync.WaitGroup
		var ok atomic.Int32
		for range 3 {
			wg.Go(func() {
				if _, err := store.Backup(t.Context(), dbPath, dir, 10, now.Add(time.Duration(round)*time.Second)); err == nil {
					ok.Add(1)
				}
			})
		}
		wg.Wait()
		if n := ok.Load(); n != 1 {
			t.Fatalf("round %d: %d runs reported success, want 1", round, n)
		}
	}
	all, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(all) != 5 {
		t.Errorf("directory holds %v, want the five copies only", all)
	}

	// A run whose second another run is still writing fails and leaves that
	// run's file alone.
	later := now.Add(time.Minute)
	other := filepath.Join(dir, strings.TrimSuffix(store.BackupFile(later), ".db")+".partial")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, later, later); err != nil {
		t.Fatal(err)
	}
	if path, err := store.Backup(t.Context(), dbPath, dir, 10, later); err == nil {
		t.Errorf("Backup reported %s while another run writes that second", path)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "x" {
		t.Errorf("the other run's file = %q, %v", b, err)
	}
}

func TestBackupSweepsInterruptedRuns(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chronicle.db")
	openProbeStore(t, dbPath)
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	file := func(name string, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	// Left by runs that died: removed.
	file("chronicle-dead.partial", old)
	file("chronicle-dead.partial-journal", old)
	file("chronicle-orphan.partial-journal", old)
	// Still being written: the journal is old, the copy is not.
	file("chronicle-live.partial", now)
	file("chronicle-live.partial-journal", old)
	// Not an unfinished copy.
	file("chronicle-notes.partial.txt", old)

	path, err := store.Backup(t.Context(), dbPath, dir, 3, now)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		filepath.Base(path),
		"chronicle-live.partial",
		"chronicle-live.partial-journal",
		"chronicle-notes.partial.txt",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("directory holds %v, want %v", got, want)
	}
}

func TestBackupPruneLeavesOtherFiles(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chronicle.db")
	kw, _ := keyring.NewLocalWrapper(keyring.GenerateKEK())
	st, err := store.Open(t.Context(), dbPath, kw, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dir := t.TempDir()
	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := range 3 {
		if _, err := store.Backup(t.Context(), dbPath, dir, 1, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("pruning removed an unrelated file")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "chronicle-*.db")); len(m) != 1 {
		t.Errorf("kept %v, want one", m)
	}
	if _, err := store.Backup(t.Context(), dbPath, dir, 0, now); err == nil {
		t.Error("keep 0 accepted")
	}
}

// backupCopyOK opens the copy at path read-only and checks that it is intact
// and holds the rows written before it was taken.
func backupCopyOK(t *testing.T, path string, wantRows int) {
	t.Helper()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1"}
	cp, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	var res string
	if err := cp.QueryRow("PRAGMA integrity_check").Scan(&res); err != nil || res != "ok" {
		t.Fatalf("%s: integrity_check = %q, %v", path, res, err)
	}
	var rows int
	if err := cp.QueryRow("SELECT count(*) FROM backup_probe").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != wantRows {
		t.Errorf("%s holds %d rows, want %d", path, rows, wantRows)
	}
}

// openProbeStore opens a store at dbPath with one row in backup_probe.
func openProbeStore(t *testing.T, dbPath string) *store.Store {
	t.Helper()
	kw, err := keyring.NewLocalWrapper(keyring.GenerateKEK())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), dbPath, kw, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Write().ExecContext(t.Context(), "CREATE TABLE backup_probe (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write().ExecContext(t.Context(), "INSERT INTO backup_probe VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestBackupRelativePaths(t *testing.T) {
	t.Chdir(t.TempDir())
	// The default data directory is "data", relative to the working directory.
	if err := os.Mkdir("data", 0o700); err != nil {
		t.Fatal(err)
	}
	openProbeStore(t, filepath.Join("data", "chronicle.db"))

	cases := []struct {
		name, dbPath, dir string
	}{
		{"relative data directory", "data/chronicle.db", "data/backups"},
		{"relative -dir", "data/chronicle.db", "copies"},
		{"relative both, dot prefix", "./data/chronicle.db", "./copies/nested"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, err := store.Backup(t.Context(), c.dbPath, c.dir, 3, time.Date(2026, 1, 2, 3, 4, 5+i, 0, time.UTC))
			if err != nil {
				t.Fatalf("Backup: %v", err)
			}
			if !filepath.IsAbs(path) {
				t.Errorf("returned path %q is not absolute", path)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("copy missing: %v", err)
			}
			backupCopyOK(t, path, 1)
		})
	}
}

// createProbeDB writes a database with one row in backup_probe at path. It
// opens the file by its escaped URI, so the path may hold ?, # and %, which
// the store's own opener does not accept.
func createProbeDB(t *testing.T, path string) {
	t.Helper()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"CREATE TABLE backup_probe (n INTEGER)",
		"INSERT INTO backup_probe VALUES (1)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackupSpecialCharacters(t *testing.T) {
	// Spaces, ?, # and % in the database's directory and file name, and in
	// the backup directory.
	root := t.TempDir()
	dbPath := filepath.Join(root, "my data ?#%", "chronicle ?#%25.db")
	if err := os.Mkdir(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	createProbeDB(t, dbPath)

	dir := filepath.Join(root, "backups ?#%20 dir")
	path, err := store.Backup(t.Context(), dbPath, dir, 3, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("copy written to %s, want inside %s", path, dir)
	}
	backupCopyOK(t, path, 1)

	// The same names, given relative to the working directory.
	t.Chdir(root)
	path, err = store.Backup(t.Context(), filepath.Join("my data ?#%", "chronicle ?#%25.db"), filepath.Join("backups ?#%20 dir", "again"), 3, time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC))
	if err != nil {
		t.Fatalf("Backup relative: %v", err)
	}
	backupCopyOK(t, path, 1)
}
