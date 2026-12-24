package app

import (
	"errors"
	"io/fs"
	"strings"
)

type exitError struct {
	code int
	err  error
}

func (e exitError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e exitError) Unwrap() error {
	return e.err
}

func withExitCode(code int, err error) error {
	if err == nil {
		return nil
	}
	return exitError{code: code, err: err}
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee exitError
	if errors.As(err, &ee) && ee.code != 0 {
		return ee.code
	}
	return 1
}

// namelessSourceError hides the path of a source and of its SQLite write-ahead log, because the errors
// of scheduled imports are logged.
type namelessSourceError struct {
	error
	path string
}

func withoutSourceName(err error, path string) error {
	if err == nil {
		return nil
	}
	return namelessSourceError{error: err, path: path}
}

func (e namelessSourceError) Error() string {
	text := e.error.Error()
	var pathErr *fs.PathError
	if errors.As(e.error, &pathErr) && (pathErr.Path == e.path || pathErr.Path == e.path+"-wal") {
		nameless := fs.PathError{Op: pathErr.Op, Path: "source" + strings.TrimPrefix(pathErr.Path, e.path), Err: pathErr.Err}
		text = strings.ReplaceAll(text, pathErr.Error(), nameless.Error())
	}
	return text
}

func (e namelessSourceError) Unwrap() error { return e.error }
