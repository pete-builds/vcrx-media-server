package io.github.pete_builds.vcrx.tv.music

import io.github.pete_builds.vcrx.tv.net.LmaArtistYears
import io.github.pete_builds.vcrx.tv.net.LmaRecording
import io.github.pete_builds.vcrx.tv.net.LmaShow
import io.github.pete_builds.vcrx.tv.net.LmaTrack
import org.junit.Assert.assertEquals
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
        // MusicPlayer opens a listen only for library tracks, whose ids are positive.
        assertTrue(LiveMusic.tracks(show).all { it.id < 0 })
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
    fun labels() {
        assertEquals("1977-05-08 · Harbor Hall", LiveMusic.night("1977-05-08", "Harbor Hall"))
        assertEquals("1977-05-08", LiveMusic.night("1977-05-08", ""))
        assertEquals("4.8 ★", LiveMusic.rating(LmaRecording("b", rating = 4.8)))
        assertNull(LiveMusic.rating(LmaRecording("b")))
        assertEquals("1 recording", LiveMusic.recordingCount(1))
        assertEquals("1,204 recordings", LiveMusic.recordingCount(1204))
    }
}
