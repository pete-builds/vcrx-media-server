package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.net.AudiobookBook
import io.github.pete_builds.vcrx.mobile.net.AudiobookFacet

/**
 * The rules of the Audiobooks dashboard, kept apart from Compose so they have unit
 * tests. It is built from the routes the server already has: Continue listening from
 * /audiobooks/continue, Recently added from the library's books newest first (one
 * page of [ROW]), whose answer also lists the library's series and authors with how
 * many books each, and a row for each of the biggest series and authors, fetched
 * on its own and capped at [ROW]. The whole library is never fetched for it: that is
 * All books, one button away.
 */
object AudiobookDashboard {
    /** The most books a row holds. */
    const val ROW = 20

    /** How many series rows, and how many author rows, the dashboard shows at most. */
    const val GROUP_ROWS = 3

    /** A series or author with a row of its own. */
    data class Group(val kind: Kind, val name: String) {
        enum class Kind { SERIES, AUTHOR }

        /** "Discworld series", "By Ursula K. Le Guin". */
        val title: String get() = if (kind == Kind.SERIES) "$name series" else "By $name"

        /** A key for the row that two groups never share. */
        val key: String get() = "${kind.name}:$name"
    }

    /** The books in progress that belong to [libraryId] (a book from an older server, with no library, shows everywhere). */
    fun continueRow(started: List<AudiobookBook>, libraryId: Long): List<AudiobookBook> =
        started.filter { it.libraryId == libraryId || it.libraryId == 0L }

    /**
     * The series rows, then the author rows: the [max] series and the [max] authors with
     * the most books, at least two each (a row of one book is not a row), biggest first,
     * then by name.
     */
    fun groups(series: List<AudiobookFacet>, authors: List<AudiobookFacet>, max: Int = GROUP_ROWS): List<Group> {
        fun top(list: List<AudiobookFacet>, kind: Group.Kind) = list.filter { it.name.isNotBlank() && it.count >= 2 }
            .sortedWith(compareByDescending<AudiobookFacet> { it.count }.thenBy(String.CASE_INSENSITIVE_ORDER) { it.name })
            .distinctBy { it.name }
            .take(max)
            .map { Group(kind, it.name) }
        return top(series, Group.Kind.SERIES) + top(authors, Group.Kind.AUTHOR)
    }
}
