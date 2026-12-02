package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.net.PodcastCategories
import io.github.pete_builds.vcrx.mobile.net.PodcastCategory
import io.github.pete_builds.vcrx.mobile.net.PodcastChartShow
import io.github.pete_builds.vcrx.mobile.net.User
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PodcastChartsTest {
    private val all = listOf(PodcastCategory(1301, "Arts"), PodcastCategory(1303, "Comedy"), PodcastCategory(1489, "News"))

    @Test
    fun offeredOnlyWithPodcastsAndSearch() {
        assertFalse(PodcastCharts.offered(null))
        assertFalse(PodcastCharts.offered(User(id = 1, username = "a", podcasts = true, podcastSearch = false)))
        assertFalse(PodcastCharts.offered(User(id = 1, username = "a", podcasts = false, podcastSearch = true)))
        assertTrue(PodcastCharts.offered(User(id = 1, username = "a", podcasts = true, podcastSearch = true)))
    }

    @Test
    fun asksOnlyBeforeTheFirstChoice() {
        assertFalse("not loaded yet", PodcastCharts.shouldAsk(null))
        assertTrue(PodcastCharts.shouldAsk(PodcastCategories(all, emptyList(), chosen = false)))
        assertFalse("picking none is a choice", PodcastCharts.shouldAsk(PodcastCategories(all, emptyList(), chosen = true)))
        assertFalse(PodcastCharts.shouldAsk(PodcastCategories(all, listOf(1303), chosen = true)))
    }

    @Test
    fun rowsFollowThePickOrderAndSkipUnknownIds() {
        val rows = PodcastCharts.pickedRows(PodcastCategories(all, listOf(1489, 9999, 1303, 1489), chosen = true))
        assertEquals(listOf("Popular in News", "Popular in Comedy"), rows.map(PodcastCharts::rowTitle))
    }

    @Test
    fun toggleAddsLastAndRemoves() {
        var picked = emptyList<Int>()
        picked = PodcastCharts.toggle(picked, 1489)
        picked = PodcastCharts.toggle(picked, 1301)
        assertEquals(listOf(1489, 1301), picked)
        picked = PodcastCharts.toggle(picked, 1489)
        assertEquals(listOf(1301), picked)
    }

    @Test
    fun subscribedFromTheServerOrFromThisScreen() {
        val show = PodcastChartShow(title = "Harbor Laughs", feedUrl = "https://feeds.example.com/harbor.xml")
        assertNull(PodcastCharts.subscribedId(show, emptyMap()))
        assertEquals(7L, PodcastCharts.subscribedId(show.copy(subscribed = true, podcastId = 7), emptyMap()))
        assertNull("subscribed without an id cannot open", PodcastCharts.subscribedId(show.copy(subscribed = true), emptyMap()))
        assertNull("an id without subscribed is not the person's", PodcastCharts.subscribedId(show.copy(podcastId = 7), emptyMap()))
        assertEquals(9L, PodcastCharts.subscribedId(show, mapOf(show.feedUrl to 9L)))
    }

    @Test
    fun noteAndInitial() {
        assertEquals("Ann · Explicit", PodcastCharts.note(PodcastChartShow(author = "Ann", explicit = true)))
        assertEquals("", PodcastCharts.note(PodcastChartShow()))
        assertEquals("H", PodcastCharts.initial("  harbor"))
        assertEquals("3", PodcastCharts.initial("\"3 Bells\""))
        assertEquals("?", PodcastCharts.initial(""))
    }
}
