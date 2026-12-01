package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.net.LmaArtistYears
import io.github.pete_builds.vcrx.mobile.net.LmaHome
import io.github.pete_builds.vcrx.mobile.net.LmaRecording
import io.github.pete_builds.vcrx.mobile.net.LmaUpload
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class LiveMusicTest {
    @Test
    fun frontPageRowsAsTheWebAndTvHaveThem() {
        val u = LmaUpload("x1", artist = "The Example Band", date = "1977-05-08", venue = "Harbor Hall", added = "2026-12-01", plays = 1_463_686, playsWeek = 3556)
        val rows = LiveMusic.homeRows(LmaHome(recent = listOf(u), popularWeek = listOf(u), allTime = listOf(u), trending = listOf(u)))
        assertEquals(listOf("recent", "popular_week", "all_time", "trending"), rows.map { it.id })
        assertEquals(listOf("New uploads", "Popular this week", "Most played of all time", "Other bands trending this week"), rows.map { it.title })
        assertEquals(listOf("Added Dec 1, 2026", "3,556 this week", "1.5M plays", "3,556 this week"), rows.map { it.note(u) })
        assertEquals(emptyList<LiveMusic.HomeRow>(), LiveMusic.homeRows(LmaHome()))
    }

    @Test
    fun yearsAndNights() {
        val a = LmaArtistYears("b", "Band", 1975, 1977)
        assertEquals(listOf(1977, 1976, 1975), LiveMusic.years(a))
        assertEquals(1976, LiveMusic.pickYear(a, 1976))
        assertEquals(1977, LiveMusic.pickYear(a, null))
        assertNull(LiveMusic.pickYear(LmaArtistYears("x"), null))
        val recs = listOf(
            LmaRecording("a", "1977-05-08", "Harbor Hall", "Port Town"),
            LmaRecording("b", "1977-05-08", " harbor  hall "),
            LmaRecording("c", "1977-05-08", "Late Club"),
            LmaRecording("u1"), LmaRecording("u2"),
        )
        val nights = LiveMusic.nights(recs)
        assertEquals(3, nights.size)
        assertEquals(listOf(null, null, "Late Club"), nights[0].recordings.map { LiveMusic.venueNote(nights[0], it) })
        assertEquals("1977-05-08 · Harbor Hall · Port Town", LiveMusic.heading(nights[0]))
        assertEquals("Undated", LiveMusic.heading(nights[1]))
    }

    @Test
    fun labels() {
        assertEquals("36K", LiveMusic.plays(35_600))
        assertEquals("9,999", LiveMusic.plays(9_999))
        assertEquals("May 8, 1977", LiveMusic.shortDate("1977-05-08"))
        assertEquals("1977", LiveMusic.shortDate("1977"))
        assertEquals("4.8 ★", LiveMusic.rating(LmaRecording("r", rating = 4.8)))
        assertEquals("1,204 recordings", LiveMusic.recordingCount(1204))
    }
}
