//go:build !vcrxdev

package main

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// The dev server's fixed Home date and its play seeding must not exist in a
// normal build: setting the variable there changes nothing.
func TestDevOverridesAreNotInNormalBuilds(t *testing.T) {
	t.Setenv("VCRX_DEV_HOME_DATE", "2026-10-31")
	if f := devHomeDate(slog.New(slog.NewTextHandler(io.Discard, nil))); f != nil {
		t.Fatalf("a normal build pinned Home's date to %v", f())
	}
	t.Setenv("VCRX_DEV_PODCAST_DIRECTORY", "http://127.0.0.1:1")
	pods := podcasts.NewService(&podcasts.Store{}, podcasts.Guard{}, t.TempDir())
	search, chart, lookup := pods.SearchURL, pods.ChartURL, pods.LookupURL
	devPodcastDirectory(pods, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if pods.SearchURL != search || pods.ChartURL != chart || pods.LookupURL != lookup {
		t.Fatalf("a normal build pointed podcast search at %s", pods.SearchURL)
	}
	for _, cmd := range []string{"dev-seed", "dev-feeds"} {
		if ok, _ := devCommand(cmd, []string{"/tmp", "127.0.0.1:0"}); ok {
			t.Fatalf("a normal build has the %s command", cmd)
		}
	}
}

// The release image is built without the vcrxdev tag; this fails the day
// someone adds it to the Dockerfile.
func TestReleaseImageHasNoDevTag(t *testing.T) {
	b, err := os.ReadFile("../../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "vcrxdev") {
		t.Fatal("the Dockerfile builds with the vcrxdev tag, which turns on development-only overrides")
	}
	if !strings.Contains(string(b), "go build") {
		t.Fatal("the Dockerfile no longer has its go build line; update this test")
	}
}
