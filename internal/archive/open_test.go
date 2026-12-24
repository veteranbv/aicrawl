package archive

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func importOne(ctx context.Context, ar *Archive, dir, id string, during func()) error {
	source := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(source, []byte(id), 0o600); err != nil {
		return err
	}
	_, err := ar.ImportStream(ctx, source, "chatgpt", "test_stream", func(emit ConversationEmitter) error {
		if err := emit(Conversation{ID: id, Provider: "chatgpt", RawID: id, Title: "Synthetic"}, nil); err != nil {
			return err
		}
		if during != nil {
			during()
		}
		return nil
	})
	return err
}

func TestImportWaitsForAnotherImport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.db")
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open first: %v", err)
	}
	defer first.Close()
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open second: %v", err)
	}
	defer second.Close()

	result := make(chan error, 1)
	if err := importOne(ctx, first, dir, "first", func() {
		go func() { result <- importOne(ctx, second, dir, "second", nil) }()
		select {
		case err := <-result:
			t.Errorf("second import did not wait for the first: %v", err)
			result <- err
		case <-time.After(300 * time.Millisecond):
		}
	}); err != nil {
		t.Fatalf("first import: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatalf("second import: %v", err)
	}
	var count int
	if err := first.DB().QueryRow(`select count(*) from conversations`).Scan(&count); err != nil {
		t.Fatalf("count conversations: %v", err)
	}
	if count != 2 {
		t.Fatalf("archived %d conversations, want 2", count)
	}
}

func TestOpenWaitsLongEnoughForALargeImport(t *testing.T) {
	ar, err := Open(context.Background(), filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer ar.Close()
	var millis int64
	if err := ar.DB().QueryRow(`pragma busy_timeout`).Scan(&millis); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	// One large session file can hold the write lock for minutes.
	if got := time.Duration(millis) * time.Millisecond; got < 5*time.Minute {
		t.Fatalf("busy_timeout = %s, want at least 5m", got)
	}
}

func TestOpenNewArchiveFromSeveralCommands(t *testing.T) {
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		path := filepath.Join(t.TempDir(), "archive.db")
		start := make(chan struct{})
		errs := make([]error, 8)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				ar, err := Open(ctx, path)
				if err == nil {
					err = ar.Close()
				}
				errs[i] = err
			}()
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d, command %d: %v", round, i, err)
			}
		}
	}
}

func TestOpenKeepsTheArchivePrivate(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.db")
	if err := os.WriteFile(existing, nil, 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	for _, path := range []string{existing, filepath.Join(dir, "missing", "new.db")} {
		ar, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("open %s: %v", filepath.Base(path), err)
		}
		for _, name := range []string{path, path + "-wal", path + "-shm"} {
			info, err := os.Stat(name)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("%s mode = %o, want 600", filepath.Base(name), info.Mode().Perm())
			}
		}
		if err := ar.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
}
