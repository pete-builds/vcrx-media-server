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
 *
 * Copied, unchanged but for the package, in the TV app (tv/.../discovery)
 * and the phone app (android/.../discovery).
 */
class ResolveQueue<T : Any>(private val max: Int, private val nameOf: (T) -> String) {
    /** One resolve in flight: [token] tells a late callback from the current one. */
    class Ticket<T>(val token: Int, val item: T)

    private val pending = ArrayDeque<T>()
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
        pending.removeAll { nameOf(it) == name }
        if (pending.size >= max) return false
        pending.addLast(item)
        return true
    }

    /** Starts the next resolve: null when one is running, none waits, or the queue is stopped. */
    fun next(): Ticket<T>? {
        if (stopped || current != null) return null
        val item = pending.removeFirstOrNull() ?: return null
        val t = Ticket(++tokens, item)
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
        pending.removeAll { nameOf(it) == name }
        current?.let { if (nameOf(it.item) == name) currentLost = true }
    }

    /** Gives up on the resolve [token] started, if it is still the current one. True when it was. */
    fun timedOut(token: Int): Boolean {
        val c = current
        if (c == null || c.token != token) return false
        current = null
        return true
    }

    /** Nothing more is resolved or listed. */
    fun stop() {
        stopped = true
        pending.clear()
        current = null
    }
}
