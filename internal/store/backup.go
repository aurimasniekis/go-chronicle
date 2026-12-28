package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// backupName matches the files Backup writes, and only those, so pruning
// never touches anything else in the directory.
var backupName = regexp.MustCompile(`^chronicle-\d{8}T\d{6}Z\.db$`)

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
// PRAGMA integrity_check before it is put in place.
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
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("backup %s already exists", dst)
	}
	sweepPartials(dir, now)
	// A unique name, so two runs in the same second never share a file.
	// VACUUM INTO accepts the empty file CreateTemp leaves.
	f, err := os.CreateTemp(dir, "chronicle-*.partial")
	if err != nil {
		return "", fmt.Errorf("create backup file: %w", err)
	}
	tmp := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := vacuumInto(ctx, dbPath, tmp); err != nil {
		_ = os.Remove(tmp)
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

// sweepPartials removes chronicle-*.partial files left by runs that died.
func sweepPartials(dir string, now time.Time) {
	old, _ := filepath.Glob(filepath.Join(dir, "chronicle-*.partial"))
	for _, p := range old {
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > stalePartial {
			_ = os.Remove(p)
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
	if err := os.Chmod(dst, 0o600); err != nil {
		return err
	}
	return checkCopy(ctx, dst)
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
