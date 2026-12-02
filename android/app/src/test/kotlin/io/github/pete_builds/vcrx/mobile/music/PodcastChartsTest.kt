package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.net.PodcastCategories
import io.github.pete_builds.vcrx.mobile.net.PodcastCategory
import io.github.pete_builds.vcrx.mobile.net.PodcastChartShow
import io.github.pete_builds.vcrx.mobile.net.PodcastSearchResult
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

    @Test
    fun aSaveBeatsALoadThatStartedBeforeIt() {
        val unchosen = PodcastCategories(all, emptyList(), chosen = false)
        val saved = PodcastCategories(all, listOf(1303), chosen = true)
        var state = PodcastCharts.CategoryState()
        val firstLoad = state.revision
        state = state.startLoad()
        // The person saves while the first load is still out...
        state = state.saved(saved)
        // ...and the first load answers late with the old, unchosen picks.
        state = state.loaded(firstLoad, unchosen)
        assertEquals(saved, state.value)
        assertFalse("the picker must not come back", PodcastCharts.shouldAsk(state.value))
        state = state.loadFailed(firstLoad, "late failure")
        assertNull(state.failed)
        // A load that starts after the save does apply.
        val next = state.revision
        state = state.startLoad().loaded(next, saved.copy(picked = listOf(1489)))
        assertEquals(listOf(1489), state.value?.picked)
    }

    @Test
    fun aFailedLoadOffersTryAgainAndAnotherLoadClearsIt() {
        var state = PodcastCharts.CategoryState()
        val started = state.revision
        state = state.startLoad().loadFailed(started, "The server did not answer.")
        assertEquals("The server did not answer.", state.failed)
        assertFalse(state.loading)
        state = state.startLoad()
        assertNull(state.failed)
        assertTrue(state.loading)
        state = state.loaded(started, PodcastCategories(all, emptyList(), chosen = false))
        assertTrue(PodcastCharts.shouldAsk(state.value))
    }

    @Test
    fun eachFeedOnceKeepsTheFirstAndDropsBlanks() {
        val results = listOf(
            PodcastSearchResult("Tide Tables", feedUrl = "https://feeds.example.com/tide.xml"),
            PodcastSearchResult("Tide Tables again", feedUrl = "https://feeds.example.com/tide.xml"),
            PodcastSearchResult("No feed", feedUrl = ""),
            PodcastSearchResult("Salty", feedUrl = "https://feeds.example.com/salty.xml"),
        )
        assertEquals(listOf("Tide Tables", "Salty"), PodcastCharts.eachFeedOnce(results) { it.feedUrl }.map { it.title })
        val shows = listOf(PodcastChartShow(title = "A", feedUrl = "f"), PodcastChartShow(title = "B", feedUrl = "f"))
        assertEquals(listOf("A"), PodcastCharts.eachFeedOnce(shows) { it.feedUrl }.map { it.title })
    }

    @Test
    fun subscribeStartsOncePerFeed() {
        assertTrue(PodcastCharts.canStartSubscribe("f", emptySet(), emptySet()))
        assertFalse("already running", PodcastCharts.canStartSubscribe("f", setOf("f"), emptySet()))
        assertFalse("already subscribed", PodcastCharts.canStartSubscribe("f", emptySet(), setOf("f")))
        assertFalse(PodcastCharts.canStartSubscribe("", emptySet(), emptySet()))
    }
}
