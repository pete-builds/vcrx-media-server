//go:build !vcrxdev

package main

import (
	"log/slog"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// devHomeDate is nil in every normal build, the release image included: Home
// goes by the real date. Only a build with -tags vcrxdev (scripts/dev-server.sh)
// reads VCRX_DEV_HOME_DATE; see dev_tagged.go.
func devHomeDate(*slog.Logger) func() time.Time { return nil }

// devCommand runs development-only subcommands; there are none in a normal build.
func devCommand(string, []string) (bool, error) { return false, nil }

// devPodcastDirectory does nothing in a normal build: podcast search and the
// Popular rows always ask Apple. Only a -tags vcrxdev build reads
// VCRX_DEV_PODCAST_DIRECTORY; see dev_tagged.go.
func devPodcastDirectory(*podcasts.Service, *slog.Logger) {}
