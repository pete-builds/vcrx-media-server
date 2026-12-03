package io.github.pete_builds.vcrx.mobile.music

import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/**
 * Subscriptions started from the Podcasts screen's Popular cards and search results,
 * by feed URL, for the whole signed-in session. AppGraph holds the one copy and runs
 * each subscription on the app's scope, so turning the phone, scrolling a card away or
 * leaving the screen and coming back never loses one: an answer that arrives after the
 * screen was rebuilt lands in [state], which the new screen reads. A show subscribed to
 * here shows as Subscribed wherever it appears again, search results included, which
 * carry no subscribed flag of their own.
 *
 * [reset] runs when the session ends or changes (sign-out, a 401, signing in, which is
 * also how the app moves to another server). Answers to subscriptions started before
 * it are dropped, so one account's shows never mark another's screen.
 */
class PodcastSubscribing(
    private val scope: CoroutineScope,
    private val subscribe: suspend (feedUrl: String) -> Long,
) {
    data class State(
        /** Subscribed here, with the person's show id. */
        val done: Map<String, Long> = emptyMap(),
        /** Running now. */
        val pending: Set<String> = emptySet(),
        /** Why a subscription failed, ready to show. */
        val errors: Map<String, String> = emptyMap(),
    )

    private val mutable = MutableStateFlow(State())

    /** Read by the screen with collectAsState, so a rebuilt screen sees what the old one started. */
    val state: StateFlow<State> = mutable.asStateFlow()

    private val session = AtomicInteger()

    /**
     * Subscribes to [feedUrl], unless that feed is already running or subscribed here.
     * [title] names the show in a failure message. Returns whether a subscription started.
     */
    fun start(feedUrl: String, title: String): Boolean {
        val at = session.get()
        var started = false
        mutable.update { s ->
            started = PodcastCharts.canStartSubscribe(feedUrl, s.pending, s.done.keys)
            if (started) s.copy(pending = s.pending + feedUrl, errors = s.errors - feedUrl) else s
        }
        if (!started) return false
        scope.launch {
            try {
                val id = subscribe(feedUrl)
                finish(at) { it.copy(done = it.done + (feedUrl to id), pending = it.pending - feedUrl) }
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
     * Forgets the show [podcastId], unsubscribed from elsewhere (its show page): every feed
     * subscribed here as that show offers Subscribe again, with no old error showing.
     */
    fun forget(podcastId: Long) {
        mutable.update { s ->
            val feeds = s.done.filterValues { it == podcastId }.keys
            s.copy(done = s.done - feeds, errors = s.errors - feeds)
        }
    }

    /** Forgets everything: the session ended or changed. Subscriptions still running answer into nothing. */
    fun reset() {
        session.incrementAndGet()
        mutable.value = State()
    }

    /** Applies [change] if the session is still the one the subscription started in. */
    private fun finish(at: Int, change: (State) -> State) {
        mutable.update { if (session.get() != at) it else change(it) }
    }
}
