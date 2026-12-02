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
     * The person's show id for a chart show, if they subscribe to it: from the server's
     * answer, or from a subscription made on this screen since ([subscribedHere], by feed URL).
     */
    fun subscribedId(show: PodcastChartShow, subscribedHere: Map<String, Long>): Long? =
        subscribedHere[show.feedUrl] ?: show.podcastId?.takeIf { show.subscribed && it > 0 }

    /** The line under a show's title: its author, and Explicit when Apple marks it. */
    fun note(show: PodcastChartShow): String = listOfNotNull(show.author.takeIf { it.isNotBlank() }, "Explicit".takeIf { show.explicit }).joinToString(" · ")

    /** The letter on a show's tile, since chart shows carry no artwork. */
    fun initial(title: String): String = title.trim().firstOrNull { it.isLetterOrDigit() }?.uppercase() ?: "?"
}
