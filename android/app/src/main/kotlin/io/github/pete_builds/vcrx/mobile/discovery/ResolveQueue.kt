package io.github.pete_builds.vcrx.mobile.discovery

/**
 * The bookkeeping for resolving found services one at a time, with no
 * Android in it so it is unit tested. [ServerDiscovery] calls it on the main
 * thread only.
 *
 * - [offer] queues a found service (at most [max], one entry per name).
 * - [next] starts the next resolve, unless one is running, and hands back a
 *   [Ticket] naming it.
 * - [finish] ends that resolve, and says whether its result may be listed:
 *   not when the service was lost while it resolved, and not when the
 *   resolve was already given up on ([timedOut]) or the queue [stop]ped.
 * - [lost] drops a service that is gone, whether still waiting or resolving.
 * - [timedOut] gives up on a resolve that never called back, so the queue
 *   moves on instead of waiting for ever.
 * - [busy] handles a resolve refused because NsdManager is still busy with
 *   one it was never able to cancel (before Android 14, after [timedOut]):
 *   the service goes back to the front of the queue and nothing starts again
 *   for a growing pause, up to [MAX_BUSY_RETRIES] times, rather than the
 *   service being dropped (discovery need not report it again).
 *
 * Copied, unchanged but for the package, in the TV app (tv/.../discovery)
 * and the phone app (android/.../discovery).
 */
class ResolveQueue<T : Any>(private val max: Int, private val nameOf: (T) -> String) {
    /** One resolve in flight: [token] tells a late callback from the current one. */
    class Ticket<T>(val token: Int, val item: T, internal val busyTries: Int = 0)

    private class Entry<T>(val item: T, val busyTries: Int)

    private val pending = ArrayDeque<Entry<T>>()
    private var heldUntil = 0L
    private var current: Ticket<T>? = null
    private var currentLost = false
    private var tokens = 0
    private var stopped = false

    /** Whether a resolve is running. */
    val resolving: Boolean get() = current != null

    /** How many services wait to be resolved. */
    val waiting: Int get() = pending.size

    /** Queues [item]; false when stopped or full. A queued service of the same name is replaced. */
    fun offer(item: T): Boolean {
        if (stopped) return false
        val name = nameOf(item)
        pending.removeAll { nameOf(it.item) == name }
        if (pending.size >= max) return false
        pending.addLast(Entry(item, 0))
        return true
    }

    /**
     * Starts the next resolve: null when one is running, none waits, the
     * queue is stopped, or it is pausing after [busy] until [heldUntil]
     * ([now] is a monotonic clock in milliseconds).
     */
    fun next(now: Long = 0L): Ticket<T>? {
        if (stopped || current != null || now < heldUntil) return null
        val e = pending.removeFirstOrNull() ?: return null
        val t = Ticket(++tokens, e.item, e.busyTries)
        current = t
        currentLost = false
        return t
    }

    /**
     * Ends the resolve [token] started. True when its result may be listed;
     * false for a resolve that is no longer current (it timed out) or whose
     * service was lost meanwhile.
     */
    fun finish(token: Int): Boolean {
        val c = current
        if (c == null || c.token != token) return false
        current = null
        return !currentLost && !stopped
    }

    /** The network says [name] has gone: it is not resolved, and a resolve under way is not listed. */
    fun lost(name: String) {
        pending.removeAll { nameOf(it.item) == name }
        current?.let { if (nameOf(it.item) == name) currentLost = true }
    }

    /** Gives up on the resolve [token] started, if it is still the current one. True when it was. */
    fun timedOut(token: Int): Boolean {
        val c = current
        if (c == null || c.token != token) return false
        current = null
        return true
    }

    /**
     * The resolve [token] started was refused because another is still
     * running. Unless the service was lost, the queue stopped, or it has been
     * refused [MAX_BUSY_RETRIES] times, it goes back to the front of the queue
     * and nothing starts before [now] plus the returned pause, in
     * milliseconds. Null when it was dropped instead, or [token] is not the
     * current resolve.
     */
    fun busy(token: Int, now: Long): Long? {
        val c = current
        if (c == null || c.token != token) return null
        current = null
        if (currentLost || stopped || c.busyTries >= MAX_BUSY_RETRIES) return null
        val name = nameOf(c.item)
        // Found again meanwhile: that newer entry stands, at the front.
        val newer = pending.firstOrNull { nameOf(it.item) == name }
        pending.removeAll { nameOf(it.item) == name }
        pending.addFirst(Entry(newer?.item ?: c.item, c.busyTries + 1))
        val pause = BUSY_PAUSE_MS shl c.busyTries.coerceAtMost(2)
        heldUntil = now + pause
        return pause
    }

    /** Nothing more is resolved or listed. */
    fun stop() {
        stopped = true
        pending.clear()
        current = null
    }

    companion object {
        /** How many times a refused resolve is tried again before the service is dropped. */
        const val MAX_BUSY_RETRIES = 5

        /** The first pause after a refusal; it doubles, up to four times this. */
        const val BUSY_PAUSE_MS = 1_000L
    }
}
