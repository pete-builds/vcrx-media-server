package io.github.pete_builds.vcrx.mobile.music

import java.io.IOException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class PodcastSubscribingTest {
    /** A server whose answer to each feed the test gives when it likes. */
    private class SlowServer {
        val asked = mutableListOf<String>()
        val answers = mutableMapOf<String, CompletableDeferred<Long>>()

        suspend fun subscribe(feed: String): Long {
            asked += feed
            return answers.getOrPut(feed) { CompletableDeferred() }.await()
        }

        fun answer(feed: String, id: Long) = answers.getOrPut(feed) { CompletableDeferred() }.complete(id)

        fun fail(feed: String, e: Exception) = answers.getOrPut(feed) { CompletableDeferred() }.completeExceptionally(e)
    }

    private fun TestScope.owner(server: SlowServer) = PodcastSubscribing(this, server::subscribe)

    @Test
    fun aSubscriptionOutlivesTheScreenThatStartedIt() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        assertTrue(subs.start("f", "Harbor Laughs"))
        advanceUntilIdle()
        // The screen is rebuilt (the phone turned, or the person left and came back): the
        // new one reads the same owner and sees the subscription still running...
        assertEquals(setOf("f"), subs.state.value.pending)
        assertFalse("no second subscribe while one runs", subs.start("f", "Harbor Laughs"))
        // ...and the answer lands where it reads.
        server.answer("f", 7)
        advanceUntilIdle()
        assertEquals(mapOf("f" to 7L), subs.state.value.done)
        assertTrue(subs.state.value.pending.isEmpty())
        // A search result for the same feed, which has no subscribed flag, offers no Subscribe.
        assertFalse(subs.start("f", "Harbor Laughs"))
        assertEquals(listOf("f"), server.asked)
    }

    @Test
    fun aFailureIsShownAndCanBeTriedAgain() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        server.fail("f", IOException("The server did not answer."))
        advanceUntilIdle()
        assertEquals(mapOf("f" to "Harbor Laughs: The server did not answer."), subs.state.value.errors)
        assertTrue(subs.state.value.pending.isEmpty())
        server.answers.remove("f")
        assertTrue(subs.start("f", "Harbor Laughs"))
        assertTrue("trying again clears the error", subs.state.value.errors.isEmpty())
        server.answer("f", 9)
        advanceUntilIdle()
        assertEquals(mapOf("f" to 9L), subs.state.value.done)
    }

    @Test
    fun anAnswerFromBeforeASessionChangeIsDropped() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        subs.start("g", "Late Static")
        advanceUntilIdle()
        // Signed out, or signed in as someone else, while both are out.
        subs.reset()
        assertEquals(PodcastSubscribing.State(), subs.state.value)
        server.answer("f", 7)
        server.fail("g", IOException("gone"))
        advanceUntilIdle()
        assertEquals("the last session's answers mark nothing", PodcastSubscribing.State(), subs.state.value)
        // The new session subscribes afresh.
        server.answers.remove("f")
        assertTrue(subs.start("f", "Harbor Laughs"))
        server.answer("f", 11)
        advanceUntilIdle()
        assertEquals(mapOf("f" to 11L), subs.state.value.done)
    }

    @Test
    fun aShowUnsubscribedElsewhereCanBeSubscribedAgain() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        subs.start("g", "Late Static")
        server.answer("f", 7)
        server.answer("g", 8)
        advanceUntilIdle()
        assertFalse(subs.start("f", "Harbor Laughs"))
        // Unsubscribed from Harbor Laughs' show page.
        subs.forget(7)
        assertEquals("only that show is forgotten", mapOf("g" to 8L), subs.state.value.done)
        server.answers.remove("f")
        assertTrue("Subscribe is offered again", subs.start("f", "Harbor Laughs"))
        server.answer("f", 12)
        advanceUntilIdle()
        assertEquals(mapOf("f" to 12L, "g" to 8L), subs.state.value.done)
    }

    @Test
    fun aBlankFeedNeverStarts() = runTest {
        val server = SlowServer()
        assertFalse(owner(server).start("", "No feed"))
        advanceUntilIdle()
        assertTrue(server.asked.isEmpty())
    }
}
