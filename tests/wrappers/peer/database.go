package peer

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// A file that SQLite's own library in C wrote, with the statements of a server
// that keeps its members: every kind of column, tables made with IF NOT EXISTS,
// a column added later, and no user_version.
//
//go:embed members.db
var members []byte

// Members writes that file.
func Members(path string) error { return os.WriteFile(path, members, 0o600) }

// Lock is another program that has a database for itself.
type Lock struct {
	db   *sql.DB
	conn *sql.Conn
}

// Take locks the database file against everybody else.
func Take(path string) (*Lock, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		return nil, err
	}
	return &Lock{db, conn}, nil
}

// Release ends the lock.
func (l *Lock) Release() {
	l.conn.ExecContext(context.Background(), "ROLLBACK")
	l.conn.Close()
	l.db.Close()
}

// Killed copies a database that is in use to another folder, as a machine that
// lost its power leaves it, and reports whether a change was half written.
func Killed(path, folder string) (bool, error) {
	journal, err := os.ReadFile(path + "-journal")
	if err != nil {
		return false, err
	}
	file, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	copied := filepath.Join(folder, filepath.Base(path))
	if err := os.WriteFile(copied+"-journal", journal, 0o600); err != nil {
		return false, err
	}
	return bytes.Contains(file, []byte("half written")), os.WriteFile(copied, file, 0o600)
}

// Contains reports whether the text is anywhere in the file.
func Contains(path, text string) (bool, error) {
	file, err := os.ReadFile(path)
	return bytes.Contains(file, []byte(text)), err
}
