package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.net.PodcastCategories
import io.github.pete_builds.vcrx.mobile.net.PodcastCategory
import io.github.pete_builds.vcrx.mobile.net.PodcastChartShow
import io.github.pete_builds.vcrx.mobile.net.User

/**
 * The rules of the Podcasts screen's Popular rows and its category picker,
 * kept apart from Compose so they have unit tests. The rows and the picker
 * exist only when the server's podcast search is on, since the server asks
 * Apple for the charts; the phone never contacts Apple itself.
 */
object PodcastCharts {
    /** Whether the Podcasts screen offers search, categories and Popular rows. */
    fun offered(me: User?): Boolean = me?.podcasts == true && me.podcastSearch

    /** Ask for categories on first open: the server has none saved for this person yet. */
    fun shouldAsk(c: PodcastCategories?): Boolean = c != null && !c.chosen

    /** The person's picked categories, in the order picked, leaving out any the server no longer lists. */
    fun pickedRows(c: PodcastCategories): List<PodcastCategory> {
        val byId = c.categories.associateBy { it.id }
        return c.picked.distinct().mapNotNull { byId[it] }
    }

    /** "Popular in Comedy". */
    fun rowTitle(c: PodcastCategory): String = "Popular in ${c.name}"

    /** Picks or unpicks [id]: a new pick goes last, so rows keep the order they were picked in. */
    fun toggle(picked: List<Int>, id: Int): List<Int> = if (id in picked) picked - id else picked + id

    /**
     * The person's show id in the server's answer for a chart show or search result, if
     * it says they subscribe ([PodcastSubscribing.State.subscribedId] adds what was
     * subscribed on the phone since that answer).
     */
    fun serverId(subscribed: Boolean?, podcastId: Long?): Long? = podcastId?.takeIf { subscribed == true && it > 0 }

    /** The line under a show's title: its author, and Explicit when Apple marks it. */
    fun note(show: PodcastChartShow): String = listOfNotNull(show.author.takeIf { it.isNotBlank() }, "Explicit".takeIf { show.explicit }).joinToString(" · ")

    /**
     * Each feed once, first kept, blank feeds dropped: the server dedupes, but a list
     * keyed by feed URL would crash on a repeat, so the phone makes sure.
     */
    fun <T> eachFeedOnce(items: List<T>, feed: (T) -> String): List<T> = items.filter { feed(it).isNotBlank() }.distinctBy(feed)

    /**
     * Whether a tap on Subscribe starts a subscription: not for a blank feed, nor while a
     * subscribe or an unsubscribe ([leaving], by feed) of that feed runs, so the two never
     * overlap. A show already subscribed offers no Subscribe at all.
     */
    fun canStartSubscribe(feedUrl: String, pending: Set<String>, leaving: Collection<String> = emptySet()): Boolean =
        feedUrl.isNotBlank() && feedUrl !in pending && feedUrl !in leaving

    /**
     * The screen's one copy of the person's categories: the first-open picker and the
     * Popular tab share it. Every load notes the [revision] it started at, and a save
     * moves the revision on, so a load that started before a save and answers after it
     * is ignored: a save always wins over an older response.
     */
    data class CategoryState(
        val value: PodcastCategories? = null,
        val loading: Boolean = false,
        val failed: String? = null,
        val revision: Int = 0,
    ) {
        fun startLoad(): CategoryState = copy(loading = true, failed = null)

        fun loaded(startedAt: Int, answer: PodcastCategories): CategoryState =
            if (startedAt != revision) this else copy(value = answer, loading = false, failed = null)

        fun loadFailed(startedAt: Int, message: String): CategoryState =
            if (startedAt != revision) this else copy(loading = false, failed = message)

        fun saved(answer: PodcastCategories): CategoryState = CategoryState(value = answer, revision = revision + 1)
    }

    /** The letter on a show's tile, since chart shows carry no artwork. */
    fun initial(title: String): String = title.trim().firstOrNull { it.isLetterOrDigit() }?.uppercase() ?: "?"
}
