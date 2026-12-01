package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/lma"
)

// live_music_archive.featured names the bands the Live Music front page is
// built around. Empty keeps the built-in list; a name that is not an
// archive.org collection, or that archive.org's search would read as an
// operator, stops the server rather than reaching archive.org.
func TestLiveMusicFeatured(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VCRX_CONFIG_DIR", dir)
	write := func(body string) {
		if err := os.WriteFile(filepath.Join(dir, "vcrx.yaml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Load()
	if err != nil || len(c.LiveMusicArchive.Featured) != 0 {
		t.Fatalf("default: %v %q", err, c.LiveMusicArchive.Featured)
	}
	write("live_music_archive:\n  enabled: true\n  featured: [GiantPandaGuerillaDubSquad, moe, TAUKband, gd77-05-08.sbd]\n")
	if c, err = Load(); err != nil || strings.Join(c.LiveMusicArchive.Featured, ",") != "GiantPandaGuerillaDubSquad,moe,TAUKband,gd77-05-08.sbd" {
		t.Fatalf("yaml: %v %q", err, c.LiveMusicArchive.Featured)
	}
	for _, bad := range []string{"Grateful Dead", "OR", "and", "-moe", "a/b", "x)", ""} {
		write(fmt.Sprintf("live_music_archive:\n  featured: [%q]\n", bad))
		if _, err := Load(); err == nil {
			t.Errorf("featured %q accepted", bad)
		}
	}
	write("live_music_archive:\n  featured: [" + strings.Repeat("Band,", lmaMaxFeatured) + "Band]\n")
	if _, err := Load(); err == nil {
		t.Errorf("%d featured bands accepted", lmaMaxFeatured+1)
	}
	write("")
	t.Setenv("VCRX_LIVE_MUSIC_ARCHIVE_FEATURED", "Lotus,Twiddle")
	if c, err = Load(); err != nil || strings.Join(c.LiveMusicArchive.Featured, ",") != "Lotus,Twiddle" {
		t.Fatalf("env: %v %q", err, c.LiveMusicArchive.Featured)
	}
}

// The config's checks are the lma package's own, so a list config accepts
// is never quietly cut down by the client, and the built-in list passes them.
func TestLiveMusicFeaturedMatchesLMA(t *testing.T) {
	if lmaMaxFeatured != lma.MaxFeatured {
		t.Fatalf("config allows %d featured bands, lma %d", lmaMaxFeatured, lma.MaxFeatured)
	}
	for _, id := range append([]string{"Grateful Dead", "a/b", "-x", "OK.band_1"}, lma.DefaultFeatured...) {
		if lmaCollection.MatchString(id) != lma.ValidID(id) {
			t.Errorf("%q: config %v, lma %v", id, lmaCollection.MatchString(id), lma.ValidID(id))
		}
	}
}
