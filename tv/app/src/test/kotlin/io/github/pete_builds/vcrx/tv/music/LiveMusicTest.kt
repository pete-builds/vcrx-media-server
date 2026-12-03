package io.github.pete_builds.vcrx.tv.music

import io.github.pete_builds.vcrx.tv.net.LmaArtistYears
import io.github.pete_builds.vcrx.tv.net.LmaHome
import io.github.pete_builds.vcrx.tv.net.LmaUpload
import io.github.pete_builds.vcrx.tv.net.LmaRecording
import io.github.pete_builds.vcrx.tv.net.LmaShow
import io.github.pete_builds.vcrx.tv.net.LmaTrack
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveMusicTest {
    private val show = LmaShow(
        id = "band1977-05-08.sbd",
        artist = "The Example Band",
        artistId = "ExampleBand",
        date = "1977-05-08",
        venue = "Harbor Hall",
        tracks = listOf(
            LmaTrack(1, "Opener", 312.4, "/api/v1/lma/shows/band1977-05-08.sbd/tracks/1/stream"),
            LmaTrack(2, "", 0.0, "/api/v1/lma/shows/band1977-05-08.sbd/tracks/2/stream"),
            LmaTrack(3, "No audio", 100.0, ""),
            LmaTrack(4, "Closer", 600.0, "/api/v1/lma/shows/band1977-05-08.sbd/tracks/4/stream"),
        ),
    )

    @Test
    fun queueKeepsOrderAndLeavesOutTracksWithoutAudio() {
        val q = LiveMusic.tracks(show)
        assertEquals(listOf(-1L, -2L, -4L), q.map { it.id })
        assertEquals("Opener", q[0].title)
        assertEquals("Track 2", q[1].title)
        assertEquals(312_400L, q[0].durationMs)
        assertNull(q[1].durationMs)
        assertTrue(q.all { it.artistName == "The Example Band" && it.albumTitle == "1977-05-08 · Harbor Hall" })
    }

    @Test
    fun queueStreamsSeekThroughVcrx() {
        val s = LiveMusic.tracks(show).first().stream!!
        assertEquals("/api/v1/lma/shows/band1977-05-08.sbd/tracks/1/stream", s.url)
        assertTrue(s.seekable)
        assertEquals("audio/mpeg", s.mimeType)
    }

    @Test
    fun trackIdsNeverLookLikeLibraryTracks() {
        // Library track ids are positive; the show page marks the playing track by id.
        assertTrue(LiveMusic.tracks(show).all { it.id < 0 })
    }

    @Test
    fun onlyLibraryTracksOpenListens() {
        assertTrue(LiveMusic.opensListen(playingEpisode = false, liveShow = null))
        assertFalse(LiveMusic.opensListen(playingEpisode = false, liveShow = "band1977-05-08.sbd"))
        assertFalse(LiveMusic.opensListen(playingEpisode = true, liveShow = null))
        // A song from another media server on the home network is not a VCRX track.
        assertFalse(LiveMusic.opensListen(playingEpisode = false, liveShow = null, homeNetwork = true))
    }

    @Test
    fun startIndexFindsTheTrackInTheQueue() {
        assertEquals(0, LiveMusic.startIndex(show, 1))
        assertEquals(2, LiveMusic.startIndex(show, 4))
        // A track with no audio, or one that is not there, starts from the top.
        assertEquals(0, LiveMusic.startIndex(show, 3))
        assertEquals(0, LiveMusic.startIndex(show, 99))
    }

    @Test
    fun yearsLatestFirst() {
        val a = LmaArtistYears("ExampleBand", "The Example Band", 1975, 1978)
        assertEquals(listOf(1978, 1977, 1976, 1975), LiveMusic.years(a))
        assertEquals(1976, LiveMusic.pickYear(a, 1976))
        assertEquals(1978, LiveMusic.pickYear(a, 1990))
        assertEquals(1978, LiveMusic.pickYear(a, null))
    }

    @Test
    fun noYearsFromAnEmptyAnswer() {
        assertEquals(emptyList<Int>(), LiveMusic.years(LmaArtistYears("x")))
        assertEquals(emptyList<Int>(), LiveMusic.years(LmaArtistYears("x", "", 1980, 1979)))
        assertNull(LiveMusic.pickYear(LmaArtistYears("x"), 1980))
    }

    @Test
    fun nightsGroupRecordingsOfOneDateInOrder() {
        val recs = listOf(
            LmaRecording("a", "1977-05-07", "Pier Ballroom", "Port Town", "AUD"),
            LmaRecording("b", "1977-05-08", "Harbor Hall", "Port Town", "SBD", 4.8),
            LmaRecording("c", "1977-05-08", "Harbor Hall", "Port Town", "Matrix"),
        )
        val nights = LiveMusic.nights(recs)
        assertEquals(listOf("1977-05-07", "1977-05-08"), nights.map { it.date })
        assertEquals(listOf("b", "c"), nights[1].recordings.map { it.id })
        assertEquals("Harbor Hall", nights[1].venue)
    }

    @Test
    fun aSecondVenueOnOneDateIsNamedOnItsRow() {
        val recs = listOf(
            LmaRecording("b", "1977-05-08", "Harbor Hall", source = "SBD"),
            LmaRecording("c", "1977-05-08", "harbor hall", source = "AUD"),
            LmaRecording("d", "1977-05-08", "Late Club", source = "AUD"),
            LmaRecording("e", "1977-05-08", "", source = "AUD"),
            LmaRecording("f", "1977-05-08", " Harbor  Hall ", source = "AUD"),
        )
        val night = LiveMusic.nights(recs).single()
        assertEquals("Harbor Hall", night.venue)
        assertEquals(listOf(null, null, "Late Club", null, null), recs.map { LiveMusic.venueNote(night, it) })
    }

    @Test
    fun undatedRecordingsAreNightsOfTheirOwn() {
        val recs = listOf(
            LmaRecording("u1", "", "Pier Ballroom"),
            LmaRecording("u2", "", "Late Club"),
            LmaRecording("b", "1977-05-08", "Harbor Hall"),
        )
        val nights = LiveMusic.nights(recs)
        assertEquals(3, nights.size)
        assertEquals(nights.size, nights.map { it.key }.toSet().size)
        assertEquals(listOf("Pier Ballroom", "Late Club", "Harbor Hall"), nights.map { it.venue })
    }

    @Test
    fun headings() {
        val n = LiveMusic.nights(listOf(LmaRecording("b", "1977-05-08", "Harbor Hall", "Port Town"))).single()
        assertEquals("1977-05-08 · Harbor Hall · Port Town", LiveMusic.heading(n))
        assertEquals("Undated", LiveMusic.heading(LiveMusic.nights(listOf(LmaRecording("u"))).single()))
    }

    @Test
    fun labels() {
        assertEquals("1977-05-08 · Harbor Hall", LiveMusic.night("1977-05-08", "Harbor Hall"))
        assertEquals("1977-05-08", LiveMusic.night("1977-05-08", ""))
        assertEquals("4.8 ★", LiveMusic.rating(LmaRecording("b", rating = 4.8)))
        assertNull(LiveMusic.rating(LmaRecording("b")))
        assertEquals("1 recording", LiveMusic.recordingCount(1))
        assertEquals("1,204 recordings", LiveMusic.recordingCount(1204))
    }

    @Test
    fun frontPageRowsInOrderEmptyOnesLeftOut() {
        val u = LmaUpload("x1", artist = "The Example Band", date = "1977-05-08", venue = "Harbor Hall", added = "2026-12-01", plays = 1_463_686, playsWeek = 3556)
        val rows = LiveMusic.homeRows(LmaHome(recent = listOf(u), allTime = listOf(u), trending = listOf(u)))
        assertEquals(listOf("recent", "all_time", "trending"), rows.map { it.id })
        assertEquals(listOf("New uploads", "Most played of all time", "Other bands trending this week"), rows.map { it.title })
        assertEquals(listOf("Added Dec 1, 2026", "1.5M plays", "3,556 this week"), rows.map { it.note(u) })
        assertEquals("1977-05-08 · Harbor Hall", LiveMusic.uploadLine(u))
        assertEquals(emptyList<LiveMusic.HomeRow>(), LiveMusic.homeRows(LmaHome()))
    }

    @Test
    fun shortDates() {
        assertEquals("Dec 1, 2026", LiveMusic.shortDate("2026-12-01"))
        assertEquals("May 8, 1977", LiveMusic.shortDate("1977-05-08"))
        assertEquals("", LiveMusic.shortDate(""))
        assertEquals("1977", LiveMusic.shortDate("1977"))
    }

    @Test
    fun playCounts() {
        assertEquals("0", LiveMusic.plays(0))
        assertEquals("9,999", LiveMusic.plays(9_999))
        assertEquals("36K", LiveMusic.plays(35_600))
        assertEquals("1.0M", LiveMusic.plays(1_000_000))
        assertEquals("0", LiveMusic.plays(-3))
    }
}
