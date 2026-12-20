package security

import (
	"archive/zip"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

func FuzzValidateZipEntry(f *testing.F) {
	f.Add("conversations.json", false)
	f.Add("nested/conversations.json", false)
	f.Add("../conversations.json", false)
	f.Add(`..\conversations.json`, false)
	f.Add("foo/../conversations.json", false)
	f.Add("/conversations.json", false)
	f.Add(`C:\conversations.json`, false)
	f.Add("C:/conversations.json", false)
	f.Add("C:conversations.json", false)
	f.Add("C:../secret.json", false)
	f.Add("conversations.json\x00.txt", false)
	f.Add(".", false)
	f.Add("./", false)
	f.Add("..", false)
	f.Add("", false)
	f.Add("   ", false)
	f.Add("conversations.json", true)

	f.Fuzz(func(t *testing.T, name string, isSymlink bool) {
		if len(name) > 4096 {
			return
		}
		entry := makeZipFile(name, isSymlink)
		err := validateZipEntry(entry)

		if isSymlink && err == nil {
			t.Fatalf("validateZipEntry accepted symlink entry %q", name)
		}
		if err == nil {
			if strings.TrimSpace(name) == "" {
				t.Fatalf("validateZipEntry accepted blank entry %q", name)
			}
			if strings.ContainsRune(name, '\x00') {
				t.Fatalf("validateZipEntry accepted NUL byte in %q", name)
			}
			normalized := strings.ReplaceAll(name, `\`, "/")
			if strings.HasPrefix(normalized, "/") {
				t.Fatalf("validateZipEntry accepted rooted path %q", name)
			}
			if len(normalized) >= 2 && (('a' <= normalized[0] && normalized[0] <= 'z') || ('A' <= normalized[0] && normalized[0] <= 'Z')) && normalized[1] == ':' {
				t.Fatalf("validateZipEntry accepted Windows drive path %q", name)
			}
			for _, seg := range strings.Split(normalized, "/") {
				if seg == ".." {
					t.Fatalf("validateZipEntry accepted .. segment in %q", name)
				}
			}
			clean := path.Clean(normalized)
			if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
				t.Fatalf("validateZipEntry accepted unsafe cleaned path %q -> %q", name, clean)
			}
		}

		// Monotonicity: hostile wrappers around any entry name must always be rejected.
		for _, hostile := range []string{
			"../" + name,
			`..\` + name,
			"/" + name,
			"C:" + name,
			"C:/" + name,
			"sub/../" + name,
			name + "\x00",
		} {
			if err := validateZipEntry(makeZipFile(hostile, false)); err == nil {
				t.Fatalf("validateZipEntry accepted hostile entry %q", hostile)
			}
		}
	})
}

func makeZipFile(name string, isSymlink bool) *zip.File {
	mode := fs.FileMode(0o644)
	if isSymlink {
		mode = os.ModeSymlink | 0o777
	}
	header := zip.FileHeader{Name: name}
	header.SetMode(mode)
	return &zip.File{FileHeader: header}
}
