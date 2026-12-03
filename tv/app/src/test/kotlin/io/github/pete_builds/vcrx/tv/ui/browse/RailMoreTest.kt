package io.github.pete_builds.vcrx.tv.ui.browse

import io.github.pete_builds.vcrx.tv.net.Library
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RailMoreTest {
    private val libs = listOf(Library(1, "Movies", "movie"), Library(2, "Books", "audiobook"), Library(3, "Music", "music"))

    @Test
    fun podcastsAudiobooksAndLiveMusicGoUnderMore() {
        val places = RailMore.places(libs, podcasts = true, liveMusic = true)
        assertEquals(listOf(PODCASTS, librarySection(2), LIVE_MUSIC), places.map { it.key })
        assertEquals(listOf("Podcasts", "Books", "Live Music"), places.map { it.label })
        assertTrue(RailMore.grouped(places))
        // Out of the rail; everything else stays.
        for (key in listOf(PODCASTS, librarySection(2), LIVE_MUSIC)) assertFalse(key, RailMore.inRail(key, places))
        for (key in listOf(HOME, librarySection(1), librarySection(3), LIVE, SEARCH, SETTINGS, RailMore.KEY)) assertTrue(key, RailMore.inRail(key, places))
    }

    @Test
    fun moreIsLitWhileOneOfItsPlacesIsOpen() {
        val places = RailMore.places(libs, podcasts = true, liveMusic = true)
        assertEquals(RailMore.KEY, RailMore.railKey(LIVE_MUSIC, places))
        assertEquals(RailMore.KEY, RailMore.railKey(librarySection(2), places))
        assertEquals(RailMore.KEY, RailMore.railKey(RailMore.KEY, places))
        assertEquals(librarySection(1), RailMore.railKey(librarySection(1), places))
    }

    @Test
    fun aLonePlaceStaysInTheRail() {
        val places = RailMore.places(libs.filter { it.kind != "audiobook" }, podcasts = false, liveMusic = true)
        assertEquals(listOf(LIVE_MUSIC), places.map { it.key })
        assertFalse(RailMore.grouped(places))
        assertTrue(RailMore.inRail(LIVE_MUSIC, places))
        assertEquals(LIVE_MUSIC, RailMore.railKey(LIVE_MUSIC, places))
        assertTrue(RailMore.places(emptyList(), podcasts = false, liveMusic = false).isEmpty())
    }

    @Test
    fun homeNetworkGoesUnderMoreLast() {
        val places = RailMore.places(libs, podcasts = true, liveMusic = true, homeNetwork = true)
        assertEquals(listOf(PODCASTS, librarySection(2), LIVE_MUSIC, HOME_NETWORK), places.map { it.key })
        assertEquals("Home network", places.last().label)
        assertEquals(RailMore.Kind.HomeNetwork, places.last().kind)
        assertFalse(RailMore.inRail(HOME_NETWORK, places))
        assertEquals(RailMore.KEY, RailMore.railKey(HOME_NETWORK, places))
        // Alone, it stays in the rail like any other place.
        val alone = RailMore.places(emptyList(), podcasts = false, liveMusic = false, homeNetwork = true)
        assertTrue(RailMore.inRail(HOME_NETWORK, alone))
    }
}
