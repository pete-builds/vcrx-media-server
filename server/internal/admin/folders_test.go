package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/db"
)

func folderAdmin(t *testing.T, roots ...string) *Admin {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "vcrx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := db.Migrate(context.Background(), conn, "", slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return &Admin{DB: conn, MediaRoots: roots}
}

// One media root that is missing (an unmounted drive) does not stop the picker
// browsing the others.
func TestFoldersSkipsMissingRoot(t *testing.T) {
	dir := t.TempDir()
	nas := filepath.Join(dir, "nas")
	if err := os.MkdirAll(filepath.Join(nas, "Movies"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := folderAdmin(t, filepath.Join(dir, "unmounted"), nas)
	top, err := a.Folders(context.Background(), "")
	if err != nil || len(top.Folders) != 1 || top.Folders[0].Path != nas {
		t.Fatalf("top = %+v, %v", top, err)
	}
	l, err := a.Folders(context.Background(), nas)
	if err != nil || len(l.Folders) != 1 || l.Folders[0].Name != "Movies" {
		t.Fatalf("nas = %+v, %v", l, err)
	}
	if _, err := a.Folders(context.Background(), filepath.Join(nas, "nope")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing folder under a present root = %v, want not exist", err)
	}
	if _, err := a.Folders(context.Background(), filepath.Join(dir, "unmounted", "Movies")); !errors.Is(err, ErrNotUnderRoot) {
		t.Fatalf("folder under the missing root = %v, want not under a root", err)
	}
}

// A folder with more subfolders than the cap lists the cap and says so.
func TestFoldersCap(t *testing.T) {
	old := maxFolders
	maxFolders = 3
	t.Cleanup(func() { maxFolders = old })
	root := t.TempDir()
	for i := range 4 {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("d%d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a := folderAdmin(t, root)
	l, err := a.Folders(context.Background(), root)
	if err != nil || len(l.Folders) != 3 || !l.Truncated || l.Folders[2].Name != "d2" {
		t.Fatalf("capped = %+v, %v", l, err)
	}
	maxFolders = 4
	if l, err := a.Folders(context.Background(), root); err != nil || len(l.Folders) != 4 || l.Truncated {
		t.Fatalf("at the cap = %+v, %v", l, err)
	}
}
