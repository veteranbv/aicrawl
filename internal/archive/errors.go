package archive

import "errors"

// ErrNoImportable reports that a source file had no messages to store.
// Directory import skips that file when errors.Is reports this error.
var ErrNoImportable = errors.New("no importable content")
