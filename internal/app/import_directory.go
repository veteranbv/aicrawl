package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openclaw/aicrawl/internal/archive"
)

type importDirectoryStats struct {
	Provider               string   `json:"provider"`
	SourceKind             string   `json:"source_kind"`
	Sources                int      `json:"sources"`
	ImportedSources        int      `json:"imported_sources"`
	AlreadyImportedSources int      `json:"already_imported_sources"`
	SkippedSources         int      `json:"skipped_sources,omitempty"`
	FailedSources          int      `json:"failed_sources,omitempty"`
	Conversations          int      `json:"conversations"`
	Messages               int      `json:"messages"`
	Attachments            int      `json:"attachments"`
	Warnings               []string `json:"warnings,omitempty"`
	PrivacyReminder        string   `json:"privacy_reminder"`

	failures sourceFailures
}

// importSource is one file to import, or a folder that could not be read.
type importSource struct {
	path string
	err  error
}

// sourceFailures holds one line for each source that could not be imported. The lines give the
// position of the source in path order and never its name.
type sourceFailures []string

func (f *sourceFailures) add(index, total int, path string, err error) {
	reason := strings.ReplaceAll(err.Error(), path, "source")
	*f = append(*f, fmt.Sprintf("source %d of %d: %s", index+1, total, reason))
}

func (f sourceFailures) err(total int) error {
	if len(f) == 0 {
		return nil
	}
	return fmt.Errorf("%d of %d sources could not be imported\n%s", len(f), total, strings.Join(limitReportWarnings(f), "\n"))
}

func importSourceIsDir(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

func inspectImportDirectory(root, provider string) (importDryRunReport, error) {
	if !supportsDirectoryImport(provider) {
		return importDryRunReport{}, fmt.Errorf("directory import requires provider openclaw, codex, gemini, claude-code, cursor, or hermes")
	}
	header, err := importSourceIdentity(provider)
	if err != nil {
		return importDryRunReport{}, err
	}
	sources, err := discoverImportSources(root, provider)
	if err != nil {
		return importDryRunReport{}, err
	}
	report := importDryRunReport{
		DryRun:          true,
		Provider:        header.Provider,
		SourceKind:      header.SourceKind,
		Sources:         len(sources),
		PrivacyReminder: "Source files contain private conversation data. Dry-run does not write the archive.",
	}
	for i, source := range sources {
		fileReport, err := importDryRunReport{}, source.err
		if err == nil {
			fileReport, err = inspectImportFile(source.path, provider)
		}
		if err != nil {
			if shouldSkipImportSourceError(err) {
				report.SkippedSources++
				report.Warnings = append(report.Warnings, skippedImportSourceWarning("inspect", i, len(sources), err))
			} else {
				report.failures.add(i, len(sources), source.path, err)
			}
			continue
		}
		report.Conversations += fileReport.Conversations
		report.Messages += fileReport.Messages
		report.Attachments += fileReport.Attachments
		report.Warnings = append(report.Warnings, fileReport.Warnings...)
	}
	report.FailedSources = len(report.failures)
	report.Warnings = limitReportWarnings(append(slices.Clone(report.failures), report.Warnings...))
	return report, nil
}

func importDirectory(ctx context.Context, ar *archive.Archive, root, provider string) (importDirectoryStats, error) {
	if !supportsDirectoryImport(provider) {
		return importDirectoryStats{}, fmt.Errorf("directory import requires provider openclaw, codex, gemini, claude-code, cursor, or hermes")
	}
	header, err := importSourceIdentity(provider)
	if err != nil {
		return importDirectoryStats{}, err
	}
	sources, err := discoverImportSources(root, provider)
	if err != nil {
		return importDirectoryStats{}, err
	}
	stats := importDirectoryStats{
		Provider:        header.Provider,
		SourceKind:      header.SourceKind,
		Sources:         len(sources),
		PrivacyReminder: "Source files still contain private conversation data. Store or delete them intentionally.",
	}
	for i, source := range sources {
		var fileStats archive.ImportStats
		err := source.err
		if err == nil {
			fileStats, err = importStream(ctx, ar, source.path, provider)
		}
		if err != nil {
			var sourceErr *archive.SourceError
			switch {
			case shouldSkipImportSourceError(err):
				stats.SkippedSources++
				stats.Warnings = append(stats.Warnings, skippedImportSourceWarning("import", i, len(sources), err))
			case errors.As(err, &sourceErr):
				stats.failures.add(i, len(sources), source.path, err)
			default:
				return importDirectoryStats{}, fmt.Errorf("import source %d of %d: %w", i+1, len(sources), err)
			}
			continue
		}
		stats.Conversations += fileStats.Conversations
		stats.Messages += fileStats.Messages
		stats.Attachments += fileStats.Attachments
		stats.Warnings = append(stats.Warnings, fileStats.Warnings...)
		if fileStats.AlreadyImported {
			stats.AlreadyImportedSources++
		} else {
			stats.ImportedSources++
		}
	}
	stats.FailedSources = len(stats.failures)
	stats.Warnings = limitReportWarnings(append(slices.Clone(stats.failures), stats.Warnings...))
	return stats, nil
}

func shouldSkipImportSourceError(err error) bool {
	return errors.Is(err, archive.ErrNoImportable)
}

func skippedImportSourceWarning(action string, index, total int, err error) string {
	return fmt.Sprintf("skipped %s source %d of %d: %s", action, index+1, total, err)
}

func discoverImportSources(root, provider string) ([]importSource, error) {
	if !supportsDirectoryImport(provider) {
		return nil, fmt.Errorf("directory import requires provider openclaw, codex, gemini, claude-code, cursor, or hermes")
	}
	if provider == "hermes" {
		stateDB := filepath.Join(root, "state.db")
		if info, err := os.Stat(stateDB); err == nil && !info.IsDir() {
			return []importSource{{path: stateDB}}, nil
		}
	}
	var sources []importSource
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			sources = append(sources, importSource{path: path, err: &archive.SourceError{Err: err}})
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if matchesImportSourceFile(path, provider) {
			sources = append(sources, importSource{path: path})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(sources, func(a, b importSource) int { return strings.Compare(a.path, b.path) })
	if len(sources) == 0 {
		return nil, fmt.Errorf("no %s source files found in directory", provider)
	}
	return sources, nil
}

func supportsDirectoryImport(provider string) bool {
	switch provider {
	case "openclaw", "codex", "gemini", "claude-code", "cursor", "hermes":
		return true
	default:
		return false
	}
}

func matchesImportSourceFile(path, provider string) bool {
	name := strings.ToLower(filepath.Base(path))
	ext := strings.ToLower(filepath.Ext(path))
	switch provider {
	case "openclaw", "codex", "claude-code":
		return ext == ".jsonl"
	case "gemini":
		return ext == ".json" && looksLikeGeminiSessionFile(path)
	case "cursor":
		return name == "store.db" || name == "state.vscdb"
	case "hermes":
		return name == "state.db" || ext == ".jsonl" || (ext == ".json" && strings.HasPrefix(name, "session_"))
	default:
		return false
	}
}

func looksLikeGeminiSessionFile(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var object map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(file, 16<<20)).Decode(&object); err != nil {
		return false
	}
	if _, ok := object["sessionId"]; !ok {
		return false
	}
	rawMessages, ok := object["messages"]
	if !ok {
		return false
	}
	var messages []json.RawMessage
	return json.Unmarshal(rawMessages, &messages) == nil
}
