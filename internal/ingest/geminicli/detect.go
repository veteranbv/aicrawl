package geminicli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// IsSessionFile reports whether a file is a Gemini CLI session. A file that has the name of a
// session but cannot be read or decoded counts as one, so that an import reports it.
func IsSessionFile(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	ext := filepath.Ext(name)
	if ext != ".json" && ext != ".jsonl" {
		return false
	}
	named := strings.HasPrefix(name, "session-")
	file, err := os.Open(path)
	if err != nil {
		return named
	}
	defer file.Close()
	found, err := hasSessionKeys(io.LimitReader(file, 16<<20), ext == ".jsonl", named)
	if errors.Is(err, io.EOF) {
		return false // empty
	}
	return found || err != nil && named
}

// hasSessionKeys looks at the first JSON value. It stops as soon as it has seen the keys, so that
// a session of any size is recognised. A .jsonl file with the name of a session needs only the ID.
func hasSessionKeys(r io.Reader, jsonl, named bool) (bool, error) {
	decoder := json.NewDecoder(r)
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false, err
	}
	id, body := false, jsonl && named
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return false, noEOF(err)
		}
		if key == "messages" {
			token, err := decoder.Token()
			if err != nil {
				return false, noEOF(err)
			}
			if token != json.Delim('[') {
				return false, nil
			}
			body = body || !jsonl
			if id && body {
				return true, nil
			}
			for decoder.More() {
				var skipped json.RawMessage
				if err := decoder.Decode(&skipped); err != nil {
					return false, noEOF(err)
				}
			}
			if _, err := decoder.Token(); err != nil {
				return false, noEOF(err)
			}
			continue
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return false, noEOF(err)
		}
		id = id || key == "sessionId" && isString(value)
		body = body || jsonl && key == "projectHash" && isString(value)
		if id && body {
			return true, nil
		}
	}
	_, err := decoder.Token()
	return false, noEOF(err)
}

func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
