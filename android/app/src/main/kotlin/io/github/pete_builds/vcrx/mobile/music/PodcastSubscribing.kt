package io.github.pete_builds.vcrx.mobile.music

import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/**
 * Subscribing and unsubscribing from the Podcasts screens, for the whole signed-in
 * session. AppGraph holds the one copy and runs every call on the app's scope, so
 * turning the phone, pressing Back or leaving the screen never cuts one off half way:
 * the server's answer always lands here, where a rebuilt screen reads it.
 *
 * The server says who subscribes to what: Popular cards and search results carry its
 * subscribed flag. This keeps only what is running ([State.pending], [State.leaving]),
 * why a subscription failed ([State.errors]), and [State.justSubscribed], which marks
 * a show Subscribed on data the screen loaded before the subscription finished. Every
 * finished subscribe or unsubscribe moves [State.revision] on; the screens reload what
 * they show when it moves, and data loaded at that revision or later is the server's
 * answer, which wins over the mark ([State.subscribedId]).
 *
 * [reset] runs when the session ends or changes (sign-out, a 401, signing in, which is
 * also how the app moves to another server). Answers to calls started before it are
 * dropped, so one account's shows never mark another's screen.
 */
class PodcastSubscribing(
    private val scope: CoroutineScope,
    private val askSubscribe: suspend (feedUrl: String) -> Long,
    private val askUnsubscribe: suspend (podcastId: Long) -> Unit,
) {
    /** A show subscribed here: the person's show id, and the revision its answer moved [State.revision] to. */
    data class Mark(val podcastId: Long, val revision: Int)

    data class State(
        /** Subscribed here, by feed URL, until the screen's next load from the server. */
        val justSubscribed: Map<String, Mark> = emptyMap(),
        /** Subscriptions running now, by feed URL. */
        val pending: Set<String> = emptySet(),
        /** Why a subscription failed, ready to show. */
        val errors: Map<String, String> = emptyMap(),
        /** Shows being unsubscribed now. */
        val leaving: Set<Long> = emptySet(),
        /** Moves on whenever a subscribe or unsubscribe finishes; screens reload on it. */
        val revision: Int = 0,
    ) {
        /**
         * The person's show id for [feedUrl] on data the screen loaded at revision
         * [loadedAt], whose own answer was [serverId] (null: not subscribed). A show
         * subscribed here after that load shows as subscribed; data loaded since is the
         * server's word, so a subscription the server no longer has never shows.
         */
        fun subscribedId(feedUrl: String, serverId: Long?, loadedAt: Int): Long? {
            val mark = justSubscribed[feedUrl]
            return if (mark != null && mark.revision > loadedAt) mark.podcastId else serverId
        }
    }

    private val mutable = MutableStateFlow(State())

    /** Read by the screens with collectAsState, so a rebuilt screen sees what the old one started. */
    val state: StateFlow<State> = mutable.asStateFlow()

    private val session = AtomicInteger()

    /** Unsubscribes running now, so a rebuilt show page can wait on the one its old page started. */
    private val leavingCalls = mutableMapOf<Long, CompletableDeferred<Result<Unit>>>()

    /**
     * Subscribes to [feedUrl], unless that feed is already running. [title] names the
     * show in a failure message. Returns whether a subscription started.
     */
    fun start(feedUrl: String, title: String): Boolean {
        val at = session.get()
        var started = false
        mutable.update { s ->
            started = PodcastCharts.canStartSubscribe(feedUrl, s.pending)
            if (started) s.copy(pending = s.pending + feedUrl, errors = s.errors - feedUrl) else s
        }
        if (!started) return false
        scope.launch {
            try {
                val id = askSubscribe(feedUrl)
                finish(at) {
                    val next = it.revision + 1
                    it.copy(justSubscribed = it.justSubscribed + (feedUrl to Mark(id, next)), pending = it.pending - feedUrl, revision = next)
                }
            } catch (e: CancellationException) {
                finish(at) { it.copy(pending = it.pending - feedUrl) }
                throw e
            } catch (e: Exception) {
                val why = "$title: ${e.message ?: "could not subscribe."}"
                finish(at) { it.copy(pending = it.pending - feedUrl, errors = it.errors + (feedUrl to why)) }
            }
        }
        return true
    }

    /**
     * Unsubscribes from the show [podcastId] and answers how it went. The call runs on
     * the app's scope: if the caller goes away first (Back, the phone turning), the
     * unsubscribe still finishes, clears what was marked here for that show and moves
     * the revision on, so every screen reloads. A second call while one runs waits on it.
     */
    suspend fun unsubscribe(podcastId: Long): Result<Unit> = leave(podcastId, scope).await()

    /** The unsubscribe of [podcastId] still running, for a rebuilt show page to wait on. */
    fun running(podcastId: Long): Deferred<Result<Unit>>? = synchronized(leavingCalls) { leavingCalls[podcastId] }

    private fun leave(podcastId: Long, on: CoroutineScope): Deferred<Result<Unit>> {
        val at = session.get()
        val answer = synchronized(leavingCalls) {
            leavingCalls[podcastId]?.let { return it }
            CompletableDeferred<Result<Unit>>().also { leavingCalls[podcastId] = it }
        }
        mutable.update { it.copy(leaving = it.leaving + podcastId) }
        on.launch {
            var outcome: Result<Unit> = Result.failure(CancellationException("The unsubscribe did not finish."))
            try {
                askUnsubscribe(podcastId)
                outcome = Result.success(Unit)
                finish(at) { s ->
                    val feeds = s.justSubscribed.filterValues { it.podcastId == podcastId }.keys
                    s.copy(justSubscribed = s.justSubscribed - feeds, errors = s.errors - feeds, leaving = s.leaving - podcastId, revision = s.revision + 1)
                }
            } catch (e: CancellationException) {
                finish(at) { it.copy(leaving = it.leaving - podcastId) }
                throw e
            } catch (e: Exception) {
                outcome = Result.failure(e)
                finish(at) { it.copy(leaving = it.leaving - podcastId) }
            } finally {
                synchronized(leavingCalls) { if (leavingCalls[podcastId] === answer) leavingCalls.remove(podcastId) }
                answer.complete(outcome)
            }
        }
        return answer
    }

    /** Forgets everything: the session ended or changed. Calls still running answer into nothing. */
    fun reset() {
        session.incrementAndGet()
        synchronized(leavingCalls) { leavingCalls.clear() }
        mutable.value = State()
    }

    /** Applies [change] if the session is still the one the call started in. */
    private fun finish(at: Int, change: (State) -> State) {
        mutable.update { if (session.get() != at) it else change(it) }
    }
}
