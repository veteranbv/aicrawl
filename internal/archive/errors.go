package archive

import (
	"errors"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrNoImportable reports that a source file had no messages to store.
// Directory import skips that file when errors.Is reports this error.
var ErrNoImportable = errors.New("no importable content")

// SourceError reports that one source could not be read, parsed or stored because of what is in it.
// The archive still works, so a directory import can go on with the next source.
type SourceError struct{ Err error }

func (e *SourceError) Error() string { return e.Err.Error() }

func (e *SourceError) Unwrap() error { return e.Err }

// archiveFailed reports whether a write failed because of the archive, such as a full disk or a
// lock, and not because of the row.
func archiveFailed(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() & 0xff {
	case sqlite3.SQLITE_CONSTRAINT, sqlite3.SQLITE_MISMATCH, sqlite3.SQLITE_TOOBIG:
		return false
	}
	return true
}
