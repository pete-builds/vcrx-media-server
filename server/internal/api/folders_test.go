package api

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Adding a library in the web app: the folder picker lists only folders under
// the media roots, and a new library starts its first scan at once.
func TestAdminAddLibraryFromWebApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	media := filepath.Dir(f.root)
	outside := filepath.Dir(media)
	for _, d := range []string{"Music", ".hidden", "@eaDir"} {
		if err := os.MkdirAll(filepath.Join(media, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(media, "loose.mkv"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(media, "escape")); err != nil {
		t.Fatal(err)
	}
	// A relative symlink to a folder in the same root is listed. An absolute
	// one is not, even pointing inside: the listing goes through os.Root, which
	// never follows an absolute link, and in a container those name host paths.
	if err := os.Symlink("Music", filepath.Join(media, "also-music")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(media, "Music"), filepath.Join(media, "abs-music")); err != nil {
		t.Fatal(err)
	}
	// A symlink to a file is not a folder, even inside the root.
	if err := os.Symlink("loose.mkv", filepath.Join(media, "file-link")); err != nil {
		t.Fatal(err)
	}
	type list struct {
		Path    string
		Parent  string
		Folders []struct{ Name, Path, Library string }
	}
	get := func(p string, want int) list {
		t.Helper()
		r := f.do("GET", "/api/v1/admin/folders?path="+url.QueryEscape(p), f.adminTok, nil)
		if r.code != want {
			t.Fatalf("folders %q: %d %s", p, r.code, r.body)
		}
		var l list
		if want == 200 {
			if err := json.Unmarshal(r.body, &l); err != nil {
				t.Fatal(err)
			}
		}
		return l
	}
	top := get("", 200)
	if len(top.Folders) != 1 || top.Folders[0].Path != media {
		t.Fatalf("top = %+v, want the one media root", top)
	}
	l := get(media, 200)
	var names []string
	for _, fo := range l.Folders {
		names = append(names, fo.Name+"="+fo.Library)
	}
	// No files, dot folders, NAS system folders, or symlinks out of the root.
	if want := []string{"also-music=", "Movies=Movies", "Music=", "TV=TV"}; !slices.Equal(names, want) || l.Parent != "" {
		t.Fatalf("media root lists %v parent %q, want %v and no parent", names, l.Parent, want)
	}
	if l := get(f.root, 200); l.Parent != media || len(l.Folders) != 2 {
		t.Fatalf("Movies = %+v", l)
	}
	for _, bad := range []string{outside, "Movies", filepath.Join(media, "escape"), filepath.Join(media, "..", "..")} {
		get(bad, 400)
	}
	get(filepath.Join(media, "nope"), 404)
	get(filepath.Join(media, "loose.mkv"), 400)
	// Through a symlink out of the root, a missing path answers as an existing
	// one does, so the picker cannot tell an admin what exists outside.
	get(filepath.Join(media, "escape", "media"), 400)
	get(filepath.Join(media, "escape", "no-such-folder"), 400)
	if r := f.do("GET", "/api/v1/admin/folders", f.friendTok, nil); r.code != 403 {
		t.Fatalf("non-admin: %d", r.code)
	}
	if r := f.do("GET", "/api/v1/admin/folders", f.adminTok, nil, "RemoteAddr", "8.8.8.8:5555"); r.code != 403 {
		t.Fatalf("admin from a public IP: %d", r.code)
	}

	r := f.do("POST", "/api/v1/admin/libraries", f.adminTok, map[string]any{"name": "Music", "kind": "music", "root_path": filepath.Join(media, "Music")})
	if r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.body)
	}
	var lib struct{ ID int64 }
	if err := json.Unmarshal(r.body, &lib); err != nil {
		t.Fatal(err)
	}
	if started := f.srv.Scans.(*fakeScans).started; !slices.Contains(started, lib.ID) {
		t.Fatalf("no first scan for library %d: started %v", lib.ID, started)
	}
	if l := get(media, 200); l.Folders[2].Library != "Music" {
		t.Fatalf("Music not marked as a library: %+v", l.Folders)
	}
	// A database failure is the server's error, not a bad request.
	if _, err := f.db.Exec(`ALTER TABLE libraries RENAME TO libraries_gone`); err != nil {
		t.Fatal(err)
	}
	get(media, 500)
}
