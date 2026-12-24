package app

import (
	"fmt"
	"io"
)

const maxReportWarnings = 100

func limitReportWarnings(warnings []string) []string {
	if len(warnings) <= maxReportWarnings {
		return warnings
	}
	out := append([]string(nil), warnings[:maxReportWarnings]...)
	out = append(out, fmt.Sprintf("truncated %d additional warnings", len(warnings)-maxReportWarnings))
	return out
}

// warningCount ends the summary of an import, because only the JSON report has the warnings.
func warningCount(warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	return fmt.Sprintf(" with %d warnings, see --json", len(warnings))
}

// writeWarnings prints each warning of a sync, for example that it stopped at its limit.
func writeWarnings(w io.Writer, warnings []string) error {
	for _, warning := range warnings {
		if err := writeTextLine(w, "warning: %s", warning); err != nil {
			return err
		}
	}
	return nil
}
