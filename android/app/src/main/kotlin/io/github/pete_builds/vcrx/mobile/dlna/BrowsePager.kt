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
     * new row (all repeats, or all left out) is followed by the next one at
     * once, so the list never waits on a page that changed nothing; paging's
     * own limits still end it. A failure throws and leaves the rows as they were.
     */
    suspend fun loadMore(): Boolean {
        if (next == null) return false
        do {
            val start = next ?: break
            val page = fetch(start, pageSize)
            val fresh = page.entries.filter { seen.add(it.id) }
            entries = entries + fresh
            next = BrowsePaging.next(start, pageSize, page)
        } while (fresh.isEmpty())
        return true
    }
}
