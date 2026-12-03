package io.github.pete_builds.vcrx.mobile.dlna

/**
 * A folder's rows, a page at a time, for a screen that loads more as the
 * list nears its end. Rows whose id was already seen are dropped, so a server
 * that repeats itself cannot list a row twice (the lists key rows by id).
 * Not thread safe: one load at a time, from one coroutine.
 */
class BrowsePager(
    private val fetch: suspend (start: Int, count: Int) -> BrowsePage,
    private val pageSize: Int = BrowsePaging.PAGE_SIZE,
) {
    private val seen = HashSet<String>()

    var entries: List<DlnaEntry> = emptyList()
        private set

    /** Where the next page starts; null once the folder is complete. */
    var next: Int? = 0
        private set

    val complete: Boolean get() = next == null

    /**
     * Loads the next page; false when there was none. A page that brings no
     * new row (all repeats) is followed by the next one at once, so the list
     * never waits on a page that changed nothing; after [MAX_EMPTY_PAGES] of
     * those in a row the folder is taken as complete, so a server repeating
     * itself costs a few requests, not a hundred. A failure throws and leaves
     * the rows as they were.
     */
    suspend fun loadMore(): Boolean {
        if (next == null) return false
        var empty = 0
        while (true) {
            val start = next ?: break
            val page = fetch(start, pageSize)
            val fresh = page.entries.filter { seen.add(it.id) }
            entries = entries + fresh
            next = BrowsePaging.next(start, pageSize, page)
            if (fresh.isNotEmpty()) break
            if (++empty >= MAX_EMPTY_PAGES) {
                next = null
                break
            }
        }
        return true
    }

    companion object {
        const val MAX_EMPTY_PAGES = 3
    }
}
