//go:build unix

package admin

import (
	"context"
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A named pipe on a share is answered at once as not a folder: opening one for
// reading would wait for a writer that never comes.
func TestFoldersNamedPipe(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := folderAdmin(t, root)
	done := make(chan error, 1)
	go func() {
		_, err := a.Folders(context.Background(), filepath.Join(root, "pipe"))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotFolder) {
			t.Fatalf("pipe = %v, want not a folder", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listing a named pipe hung")
	}
}
