package admin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pete-builds/vcrx-media-server/server/internal/fsafe"
)

// maxFolders caps one listing, so a folder of loose files cannot make a page
// thousands of rows long; Truncated says when it bit.
const maxFolders = 1000

// Folder is one directory an admin can pick as a library's root.
type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Library names the library already rooted at this folder, if one is.
	Library string `json:"library,omitempty"`
}

// FolderList is one level of the folder picker. Path "" is the top: the media
// roots themselves. Parent is "" when going up leads back to the top.
type FolderList struct {
	Path      string   `json:"path"`
	Parent    string   `json:"parent"`
	Folders   []Folder `json:"folders"`
	Truncated bool     `json:"truncated"`
}

// ErrNotUnderRoot is a folder outside every configured media root.
var ErrNotUnderRoot = errors.New("not under a configured media root")

// skipFolder hides what is never a media folder: dot folders and the ones a
// Synology or Windows share keeps for itself.
func skipFolder(name string) bool {
	switch name {
	case "@eaDir", "#recycle", "#snapshot", "$RECYCLE.BIN", "System Volume Information", "lost+found":
		return true
	}
	return strings.HasPrefix(name, ".")
}

// Folders lists the folders an admin can choose a library root from: the media
// roots at the top, then the subfolders of one under them. It never lists
// files, and never a folder outside the roots, symlinks resolved.
func (a *Admin) Folders(ctx context.Context, path string) (FolderList, error) {
	used, err := a.libraryRoots(ctx)
	if err != nil {
		return FolderList{}, err
	}
	if path == "" {
		out := FolderList{Folders: []Folder{}}
		for _, mr := range a.MediaRoots {
			if fi, err := os.Stat(mr); err == nil && fi.IsDir() {
				out.Folders = append(out.Folders, Folder{Name: mr, Path: mr, Library: used[mr]})
			}
		}
		return out, nil
	}
	if !filepath.IsAbs(path) {
		return FolderList{}, fmt.Errorf("%s: %w", path, ErrNotUnderRoot)
	}
	path = filepath.Clean(path)
	root, real := "", ""
	for _, mr := range a.MediaRoots {
		if p, err := fsafe.ResolveUnder(mr, path); err == nil {
			root, real = mr, p
			break
		} else if errors.Is(err, fs.ErrNotExist) {
			return FolderList{}, err
		}
	}
	if root == "" {
		return FolderList{}, fmt.Errorf("%s: %w", path, ErrNotUnderRoot)
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return FolderList{}, err
	}
	out := FolderList{Path: path, Folders: []Folder{}}
	if path != root {
		out.Parent = filepath.Dir(path)
	}
	for _, e := range entries {
		if skipFolder(e.Name()) {
			continue
		}
		child := filepath.Join(path, e.Name())
		if !e.IsDir() {
			// A symlink counts only when it leads to a folder inside the same root.
			if e.Type()&fs.ModeSymlink == 0 {
				continue
			}
			p, err := fsafe.ResolveUnder(root, child)
			if err != nil {
				continue
			}
			if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
				continue
			}
		}
		if len(out.Folders) == maxFolders {
			out.Truncated = true
			break
		}
		out.Folders = append(out.Folders, Folder{Name: e.Name(), Path: child, Library: used[child]})
	}
	sort.Slice(out.Folders, func(i, j int) bool {
		return strings.ToLower(out.Folders[i].Name) < strings.ToLower(out.Folders[j].Name)
	})
	return out, nil
}

func (a *Admin) libraryRoots(ctx context.Context) (map[string]string, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT name, root_path FROM libraries`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	used := map[string]string{}
	for rows.Next() {
		var name, root string
		if err := rows.Scan(&name, &root); err != nil {
			return nil, err
		}
		used[filepath.Clean(root)] = name
	}
	return used, rows.Err()
}
