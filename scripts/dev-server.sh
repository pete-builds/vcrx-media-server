#!/usr/bin/env bash
# Runs the server from source against a small synthetic library, for working on
# the web app or the API. One command: ./scripts/dev-server.sh
#
# Media, config and cache live in $VCRX_DEV_DIR (default: a folder in the
# system temp dir). The first run builds a few test clips with ffmpeg (invented
# titles, test patterns and tones) and creates the admin "dev" with the password
# "devpassword". The server listens on 127.0.0.1 only, port $VCRX_PORT (3751),
# and signs this machine in without a password.
#
# It is a development build (-tags vcrxdev): Home's seasonal rows go by
# VCRX_DEV_HOME_DATE (default 2026-10-31, so the Halloween row shows on any
# day), and "vcrx dev-seed" gives the sample library a play history for
# Trending, Most Watched and Because You Watched. Release builds have neither.
#
# A second one (its own VCRX_DEV_DIR and VCRX_PORT, and VCRX_DEV_NAME to tell
# them apart) can be linked to the first as a friend's server: both allow
# peers on loopback.
#
# Podcasts are on, with one sample show served from loopback on port
# $VCRX_PORT + 1000 (VCRX_DEV_FEED_PORT); subscribe to the URL it prints.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dir="${VCRX_DEV_DIR:-${TMPDIR:-/tmp}/vcrx-dev}"
port="${VCRX_PORT:-3751}"
media="$dir/media"

command -v go > /dev/null || { echo "dev-server: go is not on PATH" >&2; exit 1; }
command -v ffmpeg > /dev/null || { echo "dev-server: ffmpeg is not on PATH" >&2; exit 1; }
mkdir -p "$dir/config" "$dir/cache"

clip() { # out seconds vcodec acodec [extra ffmpeg args]
  local out="$1" secs="$2" vc="$3" ac="$4"
  shift 4
  [ -f "$out" ] && return
  mkdir -p "$(dirname "$out")"
  ffmpeg -loglevel error -y -f lavfi -i "testsrc2=size=1280x720:rate=24:duration=$secs" \
    -f lavfi -i "sine=frequency=440:duration=$secs" -c:v "$vc" -pix_fmt yuv420p -c:a "$ac" -ac 2 "$@" "$out"
}
cues() { # out text
  printf '1\n00:00:01,000 --> 00:00:04,000\n%s\n\n2\n00:00:05,000 --> 00:00:09,000\n%s, second line\n' "$2" "$2" > "$1"
}

if [ ! -d "$media" ]; then
  echo "dev-server: building sample media in $media"
  clip "$media/Movies/Harbor Lights (2001)/Harbor Lights (2001).mp4" 60 libx264 aac -movflags +faststart
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x1b3a6b:s=600x900" -frames:v 1 "$media/Movies/Harbor Lights (2001)/poster.jpg"
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x0d1f3a:s=1920x1080" -frames:v 1 "$media/Movies/Harbor Lights (2001)/fanart.jpg"
  # Matroska with two embedded SubRip tracks and one sidecar.
  mkdir -p "$media/Movies/Copper Valley (2015)"
  cues "$dir/a.srt" "Embedded English"
  cues "$dir/b.srt" "Eingebettet Deutsch"
  ffmpeg -loglevel error -y -f lavfi -i "testsrc2=size=1280x720:rate=24:duration=60" -f lavfi -i "sine=frequency=330:duration=60" \
    -i "$dir/a.srt" -i "$dir/b.srt" -map 0 -map 1 -map 2 -map 3 -c:v libx264 -pix_fmt yuv420p -c:a aac -c:s srt \
    -metadata:s:s:0 language=eng -metadata:s:s:1 language=ger "$media/Movies/Copper Valley (2015)/Copper Valley (2015).mkv"
  rm -f "$dir/a.srt" "$dir/b.srt"
  cues "$media/Movies/Copper Valley (2015)/Copper Valley (2015).en.srt" "Sidecar English"
  # HEVC with AC-3: most browsers refuse it, which exercises the refusal path.
  clip "$media/Movies/Night Garden (2020)/Night Garden (2020).mkv" 30 libx265 ac3 -tag:v hvc1
  clip "$media/Movies/Paper Trail (1998)/Paper Trail (1998).mp4" 30 libx264 aac
  for e in 1 2 3; do clip "$media/TV/Quiet Street/Season 01/Quiet Street - S01E0$e.mp4" 40 libx264 aac; done
  clip "$media/TV/Quiet Street/Season 02/Quiet Street - S02E01.mp4" 40 libx264 aac
fi

# A picture subtitle sidecar (PGS) beside Copper Valley, which a browser
# cannot draw: the web player lists it greyed out. Its bytes are never read,
# because the scan knows a .sup by its name and nothing converts it.
sup="$media/Movies/Copper Valley (2015)/Copper Valley (2015).fr.sup"
[ -f "$sup" ] || printf 'PG' > "$sup"

# H.264 with AC-3 audio in Matroska, the common case browsers cannot play
# directly: it plays as a converted stream (audio to AAC). Keyframes every 2 s
# and an embedded English track, to exercise seeking and subtitle timing.
river="$media/Movies/River Line (2011)/River Line (2011).mkv"
if [ ! -f "$river" ]; then
  mkdir -p "$(dirname "$river")"
  cues "$dir/r.srt" "River Line subtitle"
  ffmpeg -loglevel error -y -f lavfi -i "testsrc2=size=1280x720:rate=24:duration=90" -f lavfi -i "sine=frequency=550:duration=90" \
    -i "$dir/r.srt" -map 0 -map 1 -map 2 -c:v libx264 -g 48 -sc_threshold 0 -pix_fmt yuv420p -c:a ac3 -ac 2 -c:s srt \
    -metadata:s:s:0 language=eng "$river"
  rm -f "$dir/r.srt"
fi

# Two AC-3 audio tracks (English at 550 Hz, German at 880 Hz): a browser plays
# only the default one, so the player's Audio menu switches through a
# converted stream.
twin="$media/Movies/Twin Rivers (2018)/Twin Rivers (2018).mkv"
if [ ! -f "$twin" ]; then
  mkdir -p "$(dirname "$twin")"
  ffmpeg -loglevel error -y -f lavfi -i "testsrc2=size=1280x720:rate=24:duration=60" \
    -f lavfi -i "sine=frequency=550:duration=60" -f lavfi -i "sine=frequency=880:duration=60" \
    -map 0 -map 1 -map 2 -c:v libx264 -g 48 -sc_threshold 0 -pix_fmt yuv420p -c:a ac3 -ac 2 \
    -metadata:s:a:0 language=eng -metadata:s:a:1 language=ger "$twin"
fi

# MPEG-4 Part 2 video in AVI with MP3 audio, the old Xvid shape: no browser
# decodes the video, so it plays as a transcoded stream (H.264 made on the
# fly, MP3 copied). Keyframes only every 10 s, so a seek that started on one
# would land visibly early.
kettle="$media/Movies/Tin Kettle Road (1994)/Tin Kettle Road (1994).avi"
if [ ! -f "$kettle" ]; then
  mkdir -p "$(dirname "$kettle")"
  ffmpeg -loglevel error -y -f lavfi -i "testsrc2=size=640x360:rate=24:duration=60" -f lavfi -i "sine=frequency=660:duration=60" \
    -c:v mpeg4 -q:v 4 -g 240 -c:a libmp3lame -ac 2 "$kettle"
fi

# Music: invented artists and albums of sine and chirp tones, tagged by ffmpeg.
# A studio album with a cover.jpg and ReplayGain, a compilation without an
# album artist whose MP3s carry their own cover, an ALAC track browsers cannot
# decode (it plays converted), and a live show as tapers ship it: etree names,
# an info file, an .ffp of the FLAC fingerprints and an .md5, with tracks that
# run into each other for the gapless player.
music="$media/Music"
song() { # out seconds source codec [ffmpeg metadata and options]
  local out="$1" secs="$2" src="$3" codec="$4"
  shift 4
  [ -f "$out" ] && return
  mkdir -p "$(dirname "$out")"
  ffmpeg -loglevel error -y -f lavfi -i "$src:duration=$secs" "$@" -c:a "$codec" "$out"
}
md5of() { if command -v md5sum > /dev/null; then md5sum "$1" | cut -d' ' -f1; else md5 -q "$1"; fi; }
if [ ! -d "$music" ]; then
  echo "dev-server: building sample music in $music"
  album="$music/Glass Harbor/Signal Fires (2019)"
  n=0
  for t in "Low Tide:330" "Breakwater:392" "Undertow:440"; do
    n=$((n + 1))
    song "$album/0$n - ${t%%:*}.flac" 12 "sine=frequency=${t##*:}" flac -metadata title="${t%%:*}" -metadata artist="Glass Harbor" \
      -metadata album_artist="Glass Harbor" -metadata album="Signal Fires" -metadata track="$n/3" -metadata date=2019-04-02 \
      -metadata genre=Rock -metadata REPLAYGAIN_TRACK_GAIN="-3.10 dB" -metadata REPLAYGAIN_ALBUM_GAIN="-3.40 dB"
  done
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x14506b:s=600x600" -frames:v 1 "$album/cover.jpg"
  sampler="$music/Compilations/Night Market Sampler"
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x6b1b4f:s=500x500" -frames:v 1 "$dir/sampler.png"
  n=0
  for t in "Neon Rain:Lumen Drive:523" "Static Bloom:Cedar Static:587"; do
    n=$((n + 1))
    title="${t%%:*}" rest="${t#*:}"
    mkdir -p "$sampler"
    ffmpeg -loglevel error -y -f lavfi -i "sine=frequency=${rest##*:}:duration=10" -i "$dir/sampler.png" -map 0:a -map 1:v \
      -c:v mjpeg -disposition:v attached_pic -metadata title="$title" -metadata artist="${rest%%:*}" \
      -metadata album="Night Market Sampler" -metadata track="$n" -metadata date=2021 -c:a libmp3lame -b:a 192k "$sampler/0$n $title.mp3"
  done
  rm -f "$dir/sampler.png"
  song "$music/Cedar Static/Low Orbit/01 Apogee.m4a" 10 "sine=frequency=659" alac -metadata title=Apogee \
    -metadata artist="Cedar Static" -metadata album_artist="Cedar Static" -metadata album="Low Orbit" -metadata track=1 -metadata date=2022
  show="$music/Glass Harbor/gh2024-06-14.sbd.miller.flac16"
  n=0
  for t in "Low Tide:200" "Breakwater:300" "Undertow:400"; do
    n=$((n + 1))
    # A rising chirp, so a gap between tracks would be audible.
    song "$show/gh2024-06-14d1t0$n.flac" 5 "aevalsrc=sin(2*PI*(${t##*:}+40*t)*t):s=44100" flac -metadata title="${t%%:*}" \
      -metadata artist="Glass Harbor"
  done
  {
    printf 'Glass Harbor\r\n2024-06-14\r\nThe Lantern Room\r\nPortland, OR\r\n\r\n'
    printf 'Source: SBD > Zoom F8 > SD\r\nLineage: SD > WAV > Audacity > FLAC (level 8)\r\nTaper: Mo Ellery\r\n\r\n'
    printf 'Set 1:\r\nd1t01 Low Tide ->\r\nd1t02 Breakwater ->\r\nd1t03 Undertow\r\n'
  } > "$show/gh2024-06-14.sbd.miller.flac16.txt"
  : > "$show/gh2024-06-14.sbd.miller.flac16.ffp"
  : > "$show/gh2024-06-14.sbd.miller.flac16.md5"
  for f in "$show"/*.flac; do
    # The fingerprint is the MD5 of the decoded audio, kept in STREAMINFO.
    printf '%s:%s\r\n' "$(basename "$f")" "$(od -An -tx1 -j26 -N16 "$f" | tr -d ' \n')" >> "$show/gh2024-06-14.sbd.miller.flac16.ffp"
    printf '%s *%s\n' "$(md5of "$f")" "$(basename "$f")" >> "$show/gh2024-06-14.sbd.miller.flac16.md5"
  done
fi

# Audiobooks: invented books of tones. One M4B with three chapters from an
# ffmetadata file and a cover.jpg beside it (Author/Book), and a book of two
# MP3 files, one chapter each, in a series folder with an Audiobookshelf
# metadata.json (Author/Series/NN - Book).
books="$media/Audiobooks"
if [ ! -d "$books" ]; then
  echo "dev-server: building sample audiobooks in $books"
  sample="$books/A. Author/The Sample Book"
  mkdir -p "$sample"
  printf ';FFMETADATA1\ntitle=The Sample Book\nalbum=The Sample Book\nartist=A. Author\ncomposer=N. Narrator\ngenre=Fiction\ndate=2001\n' > "$dir/book.meta"
  printf 'description=An invented book of three short tones, for trying the player.\n' >> "$dir/book.meta"
  n=0
  for c in "Opening:0:8" "The Middle:8:16" "Ending:16:24"; do
    n=$((n + 1))
    rest="${c#*:}"
    printf '[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n' "$((${rest%%:*} * 1000))" "$((${rest##*:} * 1000))" "${c%%:*}" >> "$dir/book.meta"
  done
  ffmpeg -loglevel error -y -f lavfi -i "aevalsrc=0.3*sin(2*PI*(220+110*floor(t/8))*t):s=44100:d=24" -i "$dir/book.meta" \
    -map 0:a -map_metadata 1 -map_chapters 1 -c:a aac -b:a 64k -f mp4 "$sample/The Sample Book.m4b"
  rm -f "$dir/book.meta"
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x3a2a14:s=600x600" -frames:v 1 "$sample/cover.jpg"
  steps="$books/B. Writer/Sample Series/01 - First Steps"
  mkdir -p "$steps"
  n=0
  for t in "Arrival:330" "Departure:440"; do
    n=$((n + 1))
    song "$steps/0$n ${t%%:*}.mp3" 12 "sine=frequency=${t##*:}" libmp3lame -metadata title="${t%%:*}" -metadata album="First Steps" \
      -metadata artist="B. Writer" -metadata track="$n"
  done
  printf '{"title":"First Steps","authors":["B. Writer"],"narrators":["R. Reader"],"series":["Sample Series #1"],"publishedYear":"2020","description":"An invented book in two parts."}\n' > "$steps/metadata.json"
fi
# The series' second book, one MP3, so the audiobooks dashboard has a series
# and an author with two books each, which earns them a row. Checked on its
# own, so a dev folder made before it gets it too.
second="$books/B. Writer/Sample Series/02 - Second Steps"
if [ ! -f "$second/01 Return.mp3" ]; then
  mkdir -p "$second"
  song "$second/01 Return.mp3" 12 "sine=frequency=550" libmp3lame -metadata title="Return" -metadata album="Second Steps" \
    -metadata artist="B. Writer" -metadata track=1
  printf '{"title":"Second Steps","authors":["B. Writer"],"narrators":["R. Reader"],"series":["Sample Series #2"],"publishedYear":"2021","description":"The invented series goes on, in one part."}\n' > "$second/metadata.json"
fi

# A season with a shared theme and shared end credits, for Skip Intro and
# Skip Credits: a cold open of a different length in each episode, then the
# theme (20 s), the episode (noise unique to it), and the credits (15 s). The
# server finds the markers itself once the scans are done (marker_hours below).
theme="0.25*sin(2*PI*t*220*pow(2\,mod(floor(t*3)*5\,12)/12))*exp(-3*mod(t\,1/3))+0.15*sin(2*PI*(400*mod(t\,2)+400*mod(t\,2)*mod(t\,2)))+0.1*sin(2*PI*t*110*pow(2\,mod(floor(t/2)*7\,12)/12))*(0.6+0.4*sin(2*PI*5*t))"
credits="(0.2*sin(2*PI*t*660*pow(2\,-mod(floor(t*4)*7+floor(t/1.1)*5\,12)/12))+0.1*sin(2*PI*t*1320*pow(2\,-mod(floor(t*4)*7+floor(t/1.1)*5\,12)/12)))*exp(-5*mod(t\,0.25))+0.12*sin(2*PI*(1800*mod(t\,1.7)-300*mod(t\,1.7)*mod(t\,1.7)))"
bay="$media/TV/Lantern Bay/Season 01"
if [ ! -f "$bay/Lantern Bay - S01E03.mp4" ]; then
  mkdir -p "$bay"
  e=0
  for cold in 6 12 3; do
    e=$((e + 1))
    total=$((cold + 20 + 30 + 15))
    ffmpeg -loglevel error -y \
      -f lavfi -i "anoisesrc=color=pink:sample_rate=44100:amplitude=0.4:seed=${e}1:duration=$cold" \
      -f lavfi -i "aevalsrc=exprs='$theme':s=44100:d=20" \
      -f lavfi -i "anoisesrc=color=pink:sample_rate=44100:amplitude=0.4:seed=${e}2:duration=30" \
      -f lavfi -i "aevalsrc=exprs='$credits':s=44100:d=15" \
      -f lavfi -i "testsrc2=size=640x360:rate=24:duration=$total" \
      -filter_complex "[0:a][1:a][2:a][3:a]concat=n=4:v=0:a=1,aformat=channel_layouts=stereo[a]" \
      -map 4:v -map "[a]" -c:v libx264 -pix_fmt yuv420p -c:a aac -movflags +faststart -shortest "$bay/Lantern Bay - S01E0$e.mp4"
  done
fi

# Small extra films and shows, so Home has enough titles for its rows (a row
# needs four): horror for the Halloween row, a family Halloween film, comedy,
# action. Tiny and short, to keep the first run quick.
tiny() { # out
  [ -f "$1" ] && return
  mkdir -p "$(dirname "$1")"
  ffmpeg -loglevel error -y -f lavfi -i "testsrc2=size=320x180:rate=24:duration=4" -f lavfi -i "sine=frequency=500:duration=4" \
    -c:v libx264 -preset ultrafast -pix_fmt yuv420p -c:a aac -ac 2 "$1"
}
extra_movies=("Hollow Pines (1987)" "The Lantern Hour (1994)" "Grave Weather (2003)" "Midnight Orchard (2019)"
  "Pumpkin Patrol (2012)" "Starlight Diner (1995)" "Second Helping (2009)" "Iron Meridian (2016)")
for m in "${extra_movies[@]}"; do tiny "$media/Movies/$m/$m.mp4"; done
for s in "Lamplight Lane" "North Ferry" "Signal Hill"; do tiny "$media/TV/$s/Season 01/$s - S01E01.mp4"; done

# A download folder's leftovers that VCRX cannot play: a disc image, a job
# still unpacking, and a release only in RAR volumes. None may become a title;
# Settings > Libraries lists each under "Found but can't play". The image is a
# sparse file: the report ignores small ones. dd, not truncate, which macOS lacks.
sparse() { # out size_in_MiB
  [ -f "$1" ] && return
  mkdir -p "$(dirname "$1")"
  dd if=/dev/zero of="$1" bs=1048576 count=0 seek="$2" 2>/dev/null
}
sparse "$media/Movies/Ashfall Quarry (2007)/Ashfall.Quarry.2007.1080p.BR-25.iso" 120
tiny "$media/Movies/_UNPACK_Dune.Glass.2022.1080p.WEB-GRP/Dune.Glass.2022.1080p.WEB-GRP.mp4"
sparse "$media/Movies/Low.Orbit.2013.720p.BluRay-GRP/low.orbit.part01.rar" 1

# Extras: a trailer beside a film, two extras folders, and a show's theme
# music. None may become a title; they attach to Harbor Lights and Quiet Street.
harbor="$media/Movies/Harbor Lights (2001)"
clip "$harbor/Harbor Lights (2001)-trailer.mp4" 12 libx264 aac -movflags +faststart
clip "$harbor/Featurettes/Raising the Lighthouse.mp4" 8 libx264 aac -movflags +faststart
clip "$harbor/Deleted Scenes/The Long Night.mp4" 6 libx264 aac -movflags +faststart
# Before a movie: one pre-roll clip, in a folder outside every library.
clip "$media/Pre-Roll/Dev Countdown.mp4" 4 libx264 aac -movflags +faststart
theme="$media/TV/Quiet Street/theme.mp3"
[ -f "$theme" ] || ffmpeg -loglevel error -y -f lavfi -i "sine=frequency=262:duration=12" -c:a libmp3lame -q:a 6 "$theme"

# NFO ratings let the poster overlays show without network access; the optional
# fifth argument is more NFO XML, such as an invented cast, genres and plots.
nfo() { # dir file rating votes [extra-xml]
  [ -f "$1/$2" ] && return
  printf '<?xml version="1.0" encoding="UTF-8"?>\n<%s><ratings><rating name="imdb" max="10"><value>%s</value><votes>%s</votes></rating></ratings>%s</%s>\n' \
    "${2%.nfo}" "$3" "$4" "${5:-}" "${2%.nfo}" > "$1/$2"
}
nfo "$media/Movies/Harbor Lights (2001)" movie.nfo 8.4 310000 \
  '<actor><name>Mara Quill</name><role>Lighthouse Keeper</role><order>0</order></actor><actor><name>Tomas Brandt</name><role>Harbor Master</role><order>1</order></actor><actor><name>June Okafor</name><order>2</order></actor><genre>Drama</genre><genre>Mystery</genre><director>Ines Calloway</director><credits>Ines Calloway</credits><credits>Rafe Lindqvist</credits><country>Canada</country><premiered>2001-03-09</premiered>'
nfo "$media/Movies/Copper Valley (2015)" movie.nfo 6.9 41000 '<genre>Western</genre><genre>Drama</genre><director>Ines Calloway</director><premiered>2015-08-21</premiered>'
nfo "$media/Movies/Paper Trail (1998)" movie.nfo 7.7 88000 '<genre>Drama</genre><genre>Thriller</genre><genre>Mystery</genre><premiered>1998-05-01</premiered>'
nfo "$media/Movies/River Line (2011)" movie.nfo 7.3 64000 '<genre>Drama</genre><genre>Crime</genre><director>Ines Calloway</director><premiered>2011-09-30</premiered>'
nfo "$media/Movies/Twin Rivers (2018)" movie.nfo 7.0 27000 '<genre>Drama</genre><genre>Mystery</genre><premiered>2018-02-16</premiered>'
nfo "$media/Movies/Night Garden (2020)" movie.nfo 6.7 19000 '<genre>Fantasy</genre><genre>Drama</genre><genre>Mystery</genre><premiered>2020-10-09</premiered>'
nfo "$media/Movies/Hollow Pines (1987)" movie.nfo 7.1 52000 '<genre>Horror</genre><plot>A ranger hears something in the woods on Halloween night.</plot><premiered>1987-10-23</premiered>'
nfo "$media/Movies/The Lantern Hour (1994)" movie.nfo 7.4 91000 '<genre>Horror</genre><genre>Mystery</genre><plot>A haunted lighthouse keeps its own hours.</plot><premiered>1994-10-14</premiered>'
nfo "$media/Movies/Grave Weather (2003)" movie.nfo 6.8 40000 '<genre>Horror</genre><genre>Thriller</genre><premiered>2003-11-07</premiered>'
nfo "$media/Movies/Midnight Orchard (2019)" movie.nfo 7.0 33000 '<genre>Thriller</genre><premiered>2019-09-13</premiered>'
nfo "$media/Movies/Pumpkin Patrol (2012)" movie.nfo 6.6 12000 '<genre>Family</genre><genre>Animation</genre><mpaa>G</mpaa><plot>Three kids in costume save Halloween.</plot><premiered>2012-10-05</premiered>'
nfo "$media/Movies/Starlight Diner (1995)" movie.nfo 7.2 61000 '<genre>Comedy</genre><premiered>1995-06-02</premiered>'
nfo "$media/Movies/Second Helping (2009)" movie.nfo 6.5 22000 '<genre>Comedy</genre><genre>Romance</genre><premiered>2009-02-06</premiered>'
nfo "$media/Movies/Iron Meridian (2016)" movie.nfo 7.6 250000 '<genre>Action</genre><genre>Adventure</genre><premiered>2016-07-01</premiered>'
nfo "$media/TV/Quiet Street" tvshow.nfo 8.8 120000 '<genre>Drama</genre>'
nfo "$media/TV/Lamplight Lane" tvshow.nfo 7.9 45000 '<genre>Mystery</genre>'
nfo "$media/TV/North Ferry" tvshow.nfo 8.1 67000 '<genre>Drama</genre>'
nfo "$media/TV/Signal Hill" tvshow.nfo 7.4 21000 '<genre>Comedy</genre>'

# Podcasts: a sample show of two short episodes, served from loopback by
# "vcrx dev-feeds" (development builds only) on $VCRX_DEV_FEED_PORT, by
# default the server's port plus 1000. The server never fetches podcasts from
# a non-public address; podcasts.allow_hosts below lets it reach this one
# host, and exists for development only.
feeds="$dir/feeds"
feed_port="${VCRX_DEV_FEED_PORT:-$((port + 1000))}"
feed_base="http://127.0.0.1:$feed_port"
# The Live Music Archive: "vcrx dev-feeds" also answers like archive.org for
# one invented band (cmd/vcrx/dev_tagged.go), playing these two tracks.
if [ ! -f "$feeds/lma/t02.mp3" ]; then
  mkdir -p "$feeds/lma"
  song "$feeds/lma/t01.mp3" 20 "sine=frequency=392" libmp3lame -metadata title="Harbor Lights"
  song "$feeds/lma/t02.mp3" 15 "sine=frequency=440" libmp3lame -metadata title="Low Tide"
fi
if [ ! -f "$feeds/episode-2.mp3" ]; then
  song "$feeds/episode-1.mp3" 20 "sine=frequency=300" libmp3lame -metadata title="Episode One"
  song "$feeds/episode-2.mp3" 15 "sine=frequency=360" libmp3lame -metadata title="Episode Two"
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x2b4a3a:s=600x600" -frames:v 1 "$feeds/show.png"
  ffmpeg -loglevel error -y -f lavfi -i "color=c=0x4a2b3a:s=600x600" -frames:v 1 "$feeds/episode-2.png"
fi
rfc2822() { date -u -d "@$1" -R 2> /dev/null || date -u -r "$1" -R; } # GNU date, else BSD date
now="$(date +%s)"
cat > "$feeds/feed.xml" << XML
<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:podcast="https://podcastindex.org/namespace/1.0">
<channel>
<title>Harbor Radio Hour</title>
<link>https://podcast.example.com/harbor-radio</link>
<description>An invented show of two short tones, for trying the podcast player.</description>
<language>en</language>
<itunes:author>Dev Harbor</itunes:author>
<itunes:explicit>false</itunes:explicit>
<itunes:image href="$feed_base/show.png"/>
<item>
  <title>Episode Two: Fog Signals</title>
  <guid isPermaLink="false">harbor-radio-2</guid>
  <pubDate>$(rfc2822 "$((now - 3600))")</pubDate>
  <description><![CDATA[<p>The second invented episode: <b>fifteen seconds</b> of tone.</p>]]></description>
  <itunes:duration>0:15</itunes:duration>
  <itunes:season>1</itunes:season>
  <itunes:episode>2</itunes:episode>
  <itunes:image href="$feed_base/episode-2.png"/>
  <enclosure url="$feed_base/episode-2.mp3" type="audio/mpeg" length="$(wc -c < "$feeds/episode-2.mp3" | tr -d ' ')"/>
</item>
<item>
  <title>Episode One: Tide Tables</title>
  <guid isPermaLink="false">harbor-radio-1</guid>
  <pubDate>$(rfc2822 "$((now - 86400))")</pubDate>
  <description>The first invented episode: twenty seconds of tone.</description>
  <itunes:duration>20</itunes:duration>
  <itunes:season>1</itunes:season>
  <itunes:episode>1</itunes:episode>
  <enclosure url="$feed_base/episode-1.mp3" type="audio/mpeg" length="$(wc -c < "$feeds/episode-1.mp3" | tr -d ' ')"/>
</item>
</channel>
</rss>
XML

cat > "$dir/config/vcrx.yaml" << YAML
server_name: ${VCRX_DEV_NAME:-VCRX Dev}
# Two dev servers on this machine may link as friends' servers. Never in
# production: there a peer on loopback is the server itself.
peer_allow_loopback: true
auto_sign_in_user: dev
trusted_networks: [127.0.0.0/8, "::1/128"]
# Detect intros and credits at any hour (a real server waits for the night).
marker_hours: always
# Before a movie's pre-roll clips (a profile turns them on in Settings).
preroll_dir: $media/Pre-Roll
libraries:
  - name: Movies
    kind: movie
    path: $media/Movies
    grouping: title_year
    scan_interval_minutes: 60
    # The sample clips are 720p, so the resolution badge includes it here.
    overlays:
      - { type: rating, position: top_left, sources: [imdb, tmdb] }
      - { type: resolution, position: bottom_right, resolutions: [4K, 1080p, 720p] }
  - name: TV
    kind: show
    path: $media/TV
    scan_interval_minutes: 60
    overlays:
      - { type: ribbon }
  - name: Music
    kind: music
    path: $media/Music
    scan_interval_minutes: 60
  - name: Audiobooks
    kind: audiobook
    path: $media/Audiobooks
    scan_interval_minutes: 60
podcasts:
  enabled: true
  # Search and the Popular rows ask "vcrx dev-feeds" in place of Apple
  # (VCRX_DEV_PODCAST_DIRECTORY below): three invented shows, nothing sent out.
  search: true
  # Development only: the sample feed above, on loopback. A real server
  # leaves this out, and podcasts come from public addresses only.
  allow_hosts: ["127.0.0.1:$feed_port"]
# DLNA (off until turned on in Settings, DLNA) needs a port of its own; the
# usual 3751 is this dev server's main port.
dlna:
  port: $((port + 10))
# Discovery (mDNS) is on by default on a real server; a dev server keeps
# quiet on the LAN until turned on in Settings, Discovery.
mdns:
  enabled: false
live_music_archive:
  enabled: true
  # Development only: the invented band above, on loopback, in place of
  # archive.org. A real server leaves both out.
  base_url: "$feed_base"
  allow_hosts: ["127.0.0.1:$feed_port"]
  featured: [HarborBand]
YAML

export VCRX_CONFIG_DIR="$dir/config" VCRX_CACHE_DIR="$dir/cache" VCRX_MEDIA_ROOTS="$media"
export VCRX_BIND=127.0.0.1 VCRX_PORT="$port" VCRX_LOG_FORMAT="${VCRX_LOG_FORMAT:-text}"
export VCRX_DEV_HOME_DATE="${VCRX_DEV_HOME_DATE:-2026-10-31}"
# Podcast search and charts answer from "vcrx dev-feeds" (development builds
# only), never from Apple.
export VCRX_DEV_PODCAST_DIRECTORY="$feed_base"
# Subtitle search answers from an offline stub with invented results, so
# neither this script nor CI ever calls OpenSubtitles. 0 turns search off.
export VCRX_OPENSUBTITLES_STUB="${VCRX_OPENSUBTITLES_STUB:-1}"
# Serve the web app from the source tree, so an edit shows on reload.
export VCRX_WEB_DIR="$repo/server/web/static"
cd "$repo/server"
go build -tags vcrxdev -o "$dir/vcrx" ./cmd/vcrx
# Capture first: under pipefail, grep -q exiting at its first match would
# SIGPIPE the lister and fail the check once there is more than one user.
users="$("$dir/vcrx" user list 2> /dev/null || true)"
if ! grep -qw dev <<< "$users"; then
  echo devpassword | "$dir/vcrx" user add -username dev -admin
fi
echo "dev-server: http://127.0.0.1:$port/ (admin dev / devpassword; this machine signs in automatically)"
"$dir/vcrx" dev-feeds "$feeds" "127.0.0.1:$feed_port" &
feeder=$!
echo "dev-server: sample podcast feed at $feed_base/feed.xml"
"$dir/vcrx" serve &
server=$!
trap 'kill "$server" "$feeder" 2> /dev/null' EXIT INT TERM
# The server creates the libraries from vcrx.yaml at startup; scan them once
# now rather than waiting for the first scheduled scan.
for _ in $(seq 1 50); do
  curl -fsS "http://127.0.0.1:$port/healthz" > /dev/null 2>&1 && break
  sleep 0.2
done
# CI starts the smoke test once every scan line is printed, so hold them
# until the play history is seeded too.
scanned=""
for lib in Movies TV Music Audiobooks; do scanned+="$("$dir/vcrx" library scan -name "$lib" || true)"$'\n'; done
"$dir/vcrx" dev-seed || echo "dev-server: dev-seed failed; Home has fewer rows" >&2
printf '%s' "$scanned"
wait "$server"
