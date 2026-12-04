package live

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pete-builds/vcrx-media-server/server/internal/fsafe"
)

// Providers added in Settings > IPTV (plan step 7): a playlist link or file,
// an optional guide, and a connection limit, kept in live_sources with origin
// 'admin' and applied without a restart. vcrx.yaml's sources sit beside them,
// read-only here.

// Provider is a new provider as an admin types it.
type Provider struct {
	Name     string `json:"name"`
	Playlist string `json:"playlist"`
	Guide    string `json:"guide"`
	// MaxStreams is the provider's connection limit, 0 for none.
	MaxStreams int `json:"max_streams"`
}

// ProviderEdit is an admin's change to a provider. A nil field, and an empty
// Playlist or Guide, is left as it is: the stored link is never shown whole,
// so a form cannot send it back. RemoveGuide drops the guide.
type ProviderEdit struct {
	Name        *string `json:"name"`
	Playlist    string  `json:"playlist"`
	Guide       string  `json:"guide"`
	RemoveGuide bool    `json:"remove_guide"`
	MaxStreams  *int    `json:"max_streams"`
}

// MaxProviderStreams is the highest connection limit a provider may be given,
// the same as live_tv.max_streams for the whole server.
const MaxProviderStreams = 64

// Errors from Add, Edit and Remove.
var (
	// ErrNameTaken is a name another source has already.
	ErrNameTaken = errors.New("another IPTV provider has that name")
	// ErrFromConfig is a source listed in vcrx.yaml, which only the file changes.
	ErrFromConfig = errors.New("this provider is listed in vcrx.yaml; change it there")
)

// InvalidError is a provider the admin must correct; Msg says how, and never
// repeats a link.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, args...)}
}

func isURL(loc string) bool {
	return strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://")
}

// Redact is how a playlist or guide location is shown: a file path whole (it
// is not a secret), a link as its scheme and host only. A provider's link
// carries the account in its user part, its path (Xtream's
// /get.php/user/pass) or its query (?username=&password=), so none of them is
// shown; "/…" marks that the link has more than its host.
func Redact(loc string) string {
	if !isURL(loc) {
		if filepath.IsAbs(loc) {
			return loc
		}
		return "(hidden)"
	}
	u, err := url.Parse(loc)
	if err != nil || u.Host == "" {
		return "(hidden link)"
	}
	out := u.Scheme + "://" + u.Host
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		out += "/…"
	}
	return out
}

// linkPattern finds links in text a server did not write (ffmpeg's errors).
var linkPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s'"<>]+`)

// scrubLinks redacts every link in s, as Redact shows one, so a log line
// quoting a stream or playlist link keeps its host and loses its account.
func scrubLinks(s string) string {
	return linkPattern.ReplaceAllStringFunc(s, func(link string) string {
		u, err := url.Parse(link)
		if err != nil || u.Host == "" {
			return "(link hidden)"
		}
		return strings.ToLower(u.Scheme) + "://" + u.Host + "/…"
	})
}

// playlistReadError says why a playlist could not be parsed without quoting
// it: an admin may point a provider at any file under the config folder.
func playlistReadError(err error) error {
	switch {
	case errors.Is(err, ErrNotM3U):
		return ErrNotM3U
	case errors.Is(err, bufio.ErrTooLong):
		return errors.New("the playlist has a line longer than 64 KB")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the playlist took too long to download")
	default:
		return errors.New("the playlist could not be read to the end")
	}
}

// guideReadError is playlistReadError for a guide. XML syntax errors quote the
// text they stopped at, so only the line is kept.
func guideReadError(err error) error {
	var syntax *xml.SyntaxError
	var corrupt flate.CorruptInputError
	switch {
	case errors.Is(err, ErrNotXMLTV):
		return ErrNotXMLTV
	case errors.As(err, &syntax):
		return fmt.Errorf("the guide is not valid XML (line %d)", syntax.Line)
	case errors.Is(err, gzip.ErrHeader), errors.Is(err, gzip.ErrChecksum), errors.As(err, &corrupt):
		return errors.New("the guide is not a valid gzip file")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("the guide ends early")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the guide took too long to download")
	default:
		return errors.New("the guide could not be read")
	}
}

// openConfined opens a provider's file only under FileRoots, symlinks
// resolved at the open (fsafe.OpenUnder), and only a regular file.
func (r *Refresher) openConfined(loc, what string) (io.ReadCloser, error) {
	clean := filepath.Clean(loc)
	missing := false
	for _, root := range r.FileRoots {
		root = filepath.Clean(root)
		if !filepath.IsAbs(clean) || !fsafe.Within(root, clean) {
			continue
		}
		f, _, err := fsafe.OpenUnder(root, clean)
		if err == nil {
			return f, nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			missing = true
		}
	}
	if missing {
		return nil, fmt.Errorf("there is no %s file at %s", what, clean)
	}
	return nil, fmt.Errorf("the %s file %s is not a regular file under the config folder or a media folder", what, clean)
}

// checkLocation vets a playlist or guide location as an admin typed it and
// returns it as it is stored: an http(s) link with a host, or an absolute
// path to a regular file under FileRoots (symlinks resolved). Its messages
// never repeat a link.
func (r *Refresher) checkLocation(loc, what string) (string, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return "", invalid("Give the %s's link or file path.", what)
	}
	if len(loc) > 4096 {
		return "", invalid("The %s's link or path is longer than 4096 characters.", what)
	}
	if i := strings.Index(loc, "://"); i > 0 && !strings.ContainsAny(loc[:i], "/\\") {
		scheme := strings.ToLower(loc[:i])
		if scheme != "http" && scheme != "https" {
			return "", invalid("The %s link must start with http:// or https://.", what)
		}
		loc = scheme + loc[i:]
		u, err := url.Parse(loc)
		if err != nil || u.Host == "" || strings.ContainsAny(loc, " \t\r\n") {
			return "", invalid("The %s link is not a valid http or https link.", what)
		}
		return loc, nil
	}
	if !filepath.IsAbs(loc) {
		return "", invalid("The %s must be an http or https link, or a file path starting with /.", what)
	}
	clean := filepath.Clean(loc)
	outside := invalid("The %s file must be under the config folder or a media folder (%s).", what, strings.Join(r.FileRoots, ", "))
	missing := false
	for _, root := range r.FileRoots {
		root = filepath.Clean(root)
		// Lexically first, so a path elsewhere never touches the disk.
		if !fsafe.Within(root, clean) {
			continue
		}
		resolved, err := fsafe.ResolveUnder(root, clean)
		if errors.Is(err, fs.ErrNotExist) {
			missing = true
			continue
		}
		if err != nil {
			continue // a symlink out of the root, or an unreadable root
		}
		fi, err := os.Stat(resolved)
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() {
			return "", invalid("The %s path is not a file.", what)
		}
		return clean, nil
	}
	if missing {
		return "", invalid("There is no %s file at %s.", what, clean)
	}
	return "", outside
}

// checkName vets a provider's name: 1 to 100 characters, no control characters.
func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalid("Give the provider a name.")
	}
	if utf8.RuneCountInString(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 || !utf8.ValidString(name) {
		return "", invalid("A provider's name is at most 100 characters, with no control characters.")
	}
	return name, nil
}

func checkLimit(n int) error {
	if n < 0 || n > MaxProviderStreams {
		return invalid("The connection limit must be 0 (none) to %d.", MaxProviderStreams)
	}
	return nil
}

// inConfig reports whether vcrx.yaml lists a source by this name.
func (r *Refresher) inConfig(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.ids[name]
	return ok
}

// List is every source for Settings, vcrx.yaml's marked Retired once the file
// no longer lists them.
func (r *Refresher) List(ctx context.Context) ([]Source, error) {
	out, err := r.Store.Sources(ctx)
	if err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for i := range out {
		if out[i].Origin == OriginConfig && r.ids[out[i].Name] != out[i].ID {
			out[i].Retired = true
		}
	}
	return out, nil
}

// Add saves a provider and reads it at once (ReadNow), so its channels and
// guide are there when Add returns; a read that fails is in last_error. A name
// vcrx.yaml lists is refused (ErrNameTaken), as is one another provider has.
// A retired vcrx.yaml source of that name becomes this provider, keeping its
// id, so its channels come back with the numbers and switches they had.
func (r *Refresher) Add(ctx context.Context, p Provider) (int64, error) {
	name, err := checkName(p.Name)
	if err != nil {
		return 0, err
	}
	playlist, err := r.checkLocation(p.Playlist, "playlist")
	if err != nil {
		return 0, err
	}
	guide := ""
	if strings.TrimSpace(p.Guide) != "" {
		if guide, err = r.checkLocation(p.Guide, "guide"); err != nil {
			return 0, err
		}
	}
	if err := checkLimit(p.MaxStreams); err != nil {
		return 0, err
	}
	if r.inConfig(name) {
		return 0, ErrNameTaken
	}
	var id int64
	err = r.Store.DB.QueryRowContext(ctx, `INSERT INTO live_sources (name, url, guide_url, origin, max_streams) VALUES (?, ?, ?, 'admin', ?)
		ON CONFLICT (name) DO UPDATE SET url = excluded.url, guide_url = excluded.guide_url, origin = 'admin',
			max_streams = excluded.max_streams, last_error = NULL, guide_error = NULL
		WHERE live_sources.origin = 'config' RETURNING id`, name, playlist, null(guide), p.MaxStreams).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNameTaken
	}
	if err != nil {
		return 0, err
	}
	if err := r.reload(ctx); err != nil {
		return id, err
	}
	return id, r.ReadNow(ctx, id)
}

// Edit changes a provider added in Settings, keeping its id so its channels
// keep their numbers and switches, and reads it again at once. A new
// connection limit applies to the next stream started. vcrx.yaml's sources
// answer ErrFromConfig.
func (r *Refresher) Edit(ctx context.Context, id int64, e ProviderEdit) error {
	var name, playlist, origin string
	var guide, before sql.NullString
	var limit int
	err := r.Store.DB.QueryRowContext(ctx, `SELECT name, url, guide_url, origin, max_streams FROM live_sources WHERE id = ?`, id).
		Scan(&name, &playlist, &before, &origin, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if origin != OriginAdmin {
		return ErrFromConfig
	}
	guide = before
	if e.Name != nil {
		if name, err = checkName(*e.Name); err != nil {
			return err
		}
	}
	// An empty field, or the redacted form sent back as it was shown, keeps
	// what is stored.
	if p := strings.TrimSpace(e.Playlist); p != "" && p != Redact(playlist) {
		if playlist, err = r.checkLocation(p, "playlist"); err != nil {
			return err
		}
	}
	switch g := strings.TrimSpace(e.Guide); {
	case e.RemoveGuide:
		guide = sql.NullString{}
	case g != "" && (!guide.Valid || g != Redact(guide.String)):
		loc, err := r.checkLocation(g, "guide")
		if err != nil {
			return err
		}
		guide = sql.NullString{String: loc, Valid: true}
	}
	if e.MaxStreams != nil {
		if err := checkLimit(*e.MaxStreams); err != nil {
			return err
		}
		limit = *e.MaxStreams
	}
	if r.inConfig(name) {
		return ErrNameTaken
	}
	var other int64
	err = r.Store.DB.QueryRowContext(ctx, `SELECT id FROM live_sources WHERE name = ? AND id <> ?`, name, id).Scan(&other)
	if err == nil {
		return ErrNameTaken
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	newGuide := guide != before
	tx, err := r.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE live_sources SET name = ?, url = ?, guide_url = ?, max_streams = ? WHERE id = ? AND origin = 'admin'`,
		name, playlist, guide, limit, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound // removed meanwhile
	}
	if newGuide {
		// Another guide, or none: the old one's programmes go now, rather
		// than stay under the channels if the new one cannot be read.
		if _, err := tx.ExecContext(ctx, `DELETE FROM programs WHERE channel_id IN (SELECT id FROM channels WHERE source_id = ?)`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE live_sources SET guide_refreshed_at = NULL, guide_error = NULL, program_count = 0 WHERE id = ?`, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := r.reload(ctx); err != nil {
		return err
	}
	return r.ReadNow(ctx, id)
}

// Remove deletes a provider added in Settings, and its channels and their
// guide with it, and returns those channels' ids so streams of them can be
// stopped. It leaves the schedule at once. vcrx.yaml's sources answer
// ErrFromConfig.
func (r *Refresher) Remove(ctx context.Context, id int64) ([]int64, error) {
	var origin string
	err := r.Store.DB.QueryRowContext(ctx, `SELECT origin FROM live_sources WHERE id = ?`, id).Scan(&origin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if origin != OriginAdmin {
		return nil, ErrFromConfig
	}
	tx, err := r.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	channels, err := channelsOf(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	// Programmes and channels go by ON DELETE CASCADE; said here as well, so a
	// database opened without foreign keys does not keep them.
	for _, q := range []string{
		`DELETE FROM programs WHERE channel_id IN (SELECT id FROM channels WHERE source_id = ?)`,
		`DELETE FROM channels WHERE source_id = ?`,
		`DELETE FROM live_sources WHERE id = ? AND origin = 'admin'`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return channels, r.reload(ctx)
}

// channelsOf lists a source's channel ids inside tx.
func channelsOf(ctx context.Context, tx *sql.Tx, id int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM channels WHERE source_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var ch int64
		if err := rows.Scan(&ch); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}
