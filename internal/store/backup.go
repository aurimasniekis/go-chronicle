package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// backupName matches the files Backup writes, and only those, so pruning
// never touches anything else in the directory.
var backupName = regexp.MustCompile(`^chronicle-\d{8}T\d{6}Z\.db$`)

// partialName matches the files of an unfinished copy: the copy itself and
// what SQLite keeps beside it. The first group names the copy.
var partialName = regexp.MustCompile(`^(chronicle-.*\.partial)(-journal|-wal|-shm)?$`)

// BackupFile is the file name of a backup taken at t.
func BackupFile(t time.Time) string {
	return "chronicle-" + t.UTC().Format("20060102T150405Z") + ".db"
}

// Backup writes a consistent copy of the database at dbPath into dir, as a
// file named after the UTC time now, and then deletes all but the newest keep
// copies. It returns the path of the new copy.
//
// The database is opened read-only and without the single-writer lock, so it
// is safe beside a running server: the copy holds every transaction committed
// when it started, and writers are not blocked. The copy is checked with
// PRAGMA integrity_check before it is put in place. It never replaces a file:
// of two runs for the same second into one directory, one fails.
func Backup(ctx context.Context, dbPath, dir string, keep int, now time.Time) (string, error) {
	if keep < 1 {
		return "", fmt.Errorf("keep must be at least 1, got %d", keep)
	}
	// Absolute paths: the SQLite URIs below name files by path, and a
	// relative path would be read as the URI's host.
	dbPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("database: %w", err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("backup directory: %w", err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		return "", fmt.Errorf("database: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}
	dst := filepath.Join(dir, BackupFile(now))
	sweepPartials(dir, now)
	// The unfinished copy is named after dst and created exclusively, so only
	// one run at a time can put a file at dst. VACUUM INTO accepts the empty
	// file.
	tmp := strings.TrimSuffix(dst, ".db") + ".partial"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("backup %s is unfinished: %s exists", dst, tmp)
	}
	if err != nil {
		return "", fmt.Errorf("create backup file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	// Looked up only now: the run that held the name before may have just put
	// its copy in place.
	if _, err := os.Lstat(dst); err == nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("backup %s already exists", dst)
	}
	if err := vacuumInto(ctx, dbPath, tmp); err != nil {
		// A copy that failed to write can leave SQLite's journal beside it.
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			_ = os.Remove(tmp + suffix)
		}
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("move backup into place: %w", err)
	}
	if err := pruneBackups(dir, keep); err != nil {
		return dst, err
	}
	return dst, nil
}

// stalePartial is how old an unfinished copy must be before a later run
// deletes it: long enough not to touch one another run is still writing.
const stalePartial = time.Hour

// sweepPartials removes the files of unfinished copies left by runs that died.
// The files of one copy go together, once none of them has changed for
// stalePartial: a journal can stay unchanged while its copy is still written.
func sweepPartials(dir string, now time.Time) {
	entries, _ := os.ReadDir(dir)
	files := map[string][]string{}
	recent := map[string]bool{}
	for _, e := range entries {
		m := partialName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files[m[1]] = append(files[m[1]], e.Name())
		if now.Sub(fi.ModTime()) <= stalePartial {
			recent[m[1]] = true
		}
	}
	for partial, names := range files {
		if recent[partial] {
			continue
		}
		for _, name := range names {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func vacuumInto(ctx context.Context, src, dst string) (err error) {
	dsn, err := fileURI(src, url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(30000)"}})
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return fmt.Errorf("copy database: %w", err)
	}
	return finishCopy(ctx, dst, checkCopy)
}

// finishCopy makes the written copy private and checks it. The check only reads,
// so the copy is marked as changed first: it then has stalePartial for the check
// before a later run takes it for abandoned.
func finishCopy(ctx context.Context, path string, check func(context.Context, string) error) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		return err
	}
	return check(ctx, path)
}

// fileURI returns the SQLite URI of the file at path with the given query
// parameters. The path is made absolute first, so a relative path does not
// become the URI's host, and its ?, # and % are escaped, so SQLite reads them
// as part of the name.
func fileURI(path string, query url.Values) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: query.Encode()}
	return u.String(), nil
}

func checkCopy(ctx context.Context, path string) (err error) {
	dsn, err := fileURI(path, url.Values{"mode": {"ro"}, "immutable": {"1"}})
	if err != nil {
		return fmt.Errorf("check backup: %w", err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return fmt.Errorf("check backup: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("backup failed its integrity check: %s", res)
	}
	return nil
}

func pruneBackups(dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list backups: %w", err)
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && backupName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // the timestamp sorts oldest first
	var errs []error
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
			errs = append(errs, err)
		}
		names = names[1:]
	}
	return errors.Join(errs...)
}
