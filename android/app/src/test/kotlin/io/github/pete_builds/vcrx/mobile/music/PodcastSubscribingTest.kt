package io.github.pete_builds.vcrx.mobile.music

import java.io.IOException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class PodcastSubscribingTest {
    /** A server whose answer to each call the test gives when it likes. */
    private class SlowServer {
        val asked = mutableListOf<String>()
        val answers = mutableMapOf<String, CompletableDeferred<Long>>()
        val leaves = mutableMapOf<Long, CompletableDeferred<Unit>>()

        suspend fun subscribe(feed: String): Long {
            asked += feed
            return answers.getOrPut(feed) { CompletableDeferred() }.await()
        }

        suspend fun unsubscribe(id: Long) {
            asked += "-$id"
            leaves.getOrPut(id) { CompletableDeferred() }.await()
        }

        fun answer(feed: String, id: Long) = answers.getOrPut(feed) { CompletableDeferred() }.complete(id)

        fun fail(feed: String, e: Exception) = answers.getOrPut(feed) { CompletableDeferred() }.completeExceptionally(e)

        fun left(id: Long) = leaves.getOrPut(id) { CompletableDeferred() }.complete(Unit)

        fun refuseLeave(id: Long, e: Exception) = leaves.getOrPut(id) { CompletableDeferred() }.completeExceptionally(e)
    }

    private fun TestScope.owner(server: SlowServer) = PodcastSubscribing(this, server::subscribe, server::unsubscribe)

    @Test
    fun aSubscriptionOutlivesTheScreenThatStartedIt() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        // The screen loaded its chart at revision 0, when the show was not subscribed.
        val loadedAt = subs.state.value.revision
        assertTrue(subs.start("f", "Harbor Laughs"))
        advanceUntilIdle()
        // The screen is rebuilt (the phone turned, or the person left and came back): the
        // new one reads the same owner and sees the subscription still running...
        assertEquals(setOf("f"), subs.state.value.pending)
        assertFalse("no second subscribe while one runs", subs.start("f", "Harbor Laughs"))
        // ...and the answer lands where it reads: Subscribed on the data loaded before it.
        server.answer("f", 7)
        advanceUntilIdle()
        val s = subs.state.value
        assertTrue(s.pending.isEmpty())
        assertEquals(7L, s.subscribedId("f", null, loadedAt))
        assertEquals("the screens reload", 1, s.revision)
        // Once the reload lands, the server's flag is what shows.
        assertEquals(7L, s.subscribedId("f", 7, s.revision))
        assertEquals(listOf("f"), server.asked)
    }

    /**
     * Codex P2 (b): the subscribe answer is slow, and the show is unsubscribed (from its
     * show page, or another phone) before it lands. The late answer must not keep the
     * show marked Subscribed once the screen's next load from the server lands.
     */
    @Test
    fun aLateSubscribeAnswerAfterAnUnsubscribeDoesNotOutliveTheNextLoad() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        advanceUntilIdle()
        // The server committed the subscription as show 7; the answer is still on its way.
        // Meanwhile the show is unsubscribed, and that answer arrives first.
        launch { subs.unsubscribe(7, "f") }
        advanceUntilIdle()
        server.left(7)
        advanceUntilIdle()
        assertEquals(1, subs.state.value.revision)
        // Now the late subscribe answer lands.
        server.answer("f", 7)
        advanceUntilIdle()
        val s = subs.state.value
        assertEquals("the late answer moves the revision on, so the screens reload", 2, s.revision)
        // The reload asks the server, which says the show is not subscribed: that wins.
        assertNull(s.subscribedId("f", null, s.revision))
        // A search result loaded before it all (searches never reload) does not say
        // Subscribed either: the answer was overtaken by the unsubscribe, so it marks nothing.
        assertTrue(s.justSubscribed.isEmpty())
        assertNull(s.subscribedId("f", null, 0))
        // And a later Subscribe works as ever.
        server.answers.remove("f")
        assertTrue(subs.start("f", "Harbor Laughs"))
        server.answer("f", 8)
        advanceUntilIdle()
        assertEquals(8L, subs.state.value.subscribedId("f", null, s.revision))
    }

    /**
     * Codex P2 (a): Back, or the phone turning, while the show page's unsubscribe is out
     * cancels the page's own coroutine. The unsubscribe must still finish, clear what was
     * marked for that show and move the revision on, so the Podcasts screen reloads.
     */
    @Test
    fun anUnsubscribeFinishesWhenTheCallerGoesAway() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        val before = subs.state.value.revision
        subs.start("f", "Harbor Laughs")
        server.answer("f", 7)
        advanceUntilIdle()
        assertEquals(7L, subs.state.value.subscribedId("f", null, before))
        var told: Result<Unit>? = null
        val page = launch { told = subs.unsubscribe(7, "f") }
        advanceUntilIdle()
        assertEquals(mapOf(7L to "f"), subs.state.value.leaving)
        page.cancel() // the show page is gone
        advanceUntilIdle()
        server.left(7)
        advanceUntilIdle()
        val s = subs.state.value
        assertTrue("the mark for show 7 is gone", s.justSubscribed.isEmpty())
        assertNull("old data shows Subscribe again", s.subscribedId("f", null, before))
        assertTrue(s.leaving.isEmpty())
        assertEquals("the screens reload", 2, s.revision)
        assertNull("the page that left is not told", told)
        assertNull(subs.running(7))
        assertEquals(listOf("f", "-7"), server.asked)
    }

    @Test
    fun aRebuiltShowPageWaitsOnTheUnsubscribeStillRunning() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        var first: Result<Unit>? = null
        val page = launch { first = subs.unsubscribe(9, "n") }
        advanceUntilIdle()
        page.cancel()
        val running = subs.running(9)
        assertTrue(running != null)
        var second: Result<Unit>? = null
        launch { second = subs.unsubscribe(9, "n") }
        advanceUntilIdle()
        assertSame("a second tap waits on the same call", running, subs.running(9))
        server.left(9)
        advanceUntilIdle()
        assertNull(first)
        assertTrue(running!!.await().isSuccess)
        assertTrue(second!!.isSuccess)
        assertEquals("the server is asked once", listOf("-9"), server.asked)
    }

    @Test
    fun aRefusedUnsubscribeIsToldAndChangesNothing() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        server.answer("f", 7)
        advanceUntilIdle()
        val s0 = subs.state.value
        var told: Result<Unit>? = null
        launch { told = subs.unsubscribe(7, "f") }
        advanceUntilIdle()
        server.refuseLeave(7, IOException("The server did not answer."))
        advanceUntilIdle()
        assertEquals("The server did not answer.", told!!.exceptionOrNull()?.message)
        assertEquals(s0, subs.state.value)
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
        assertEquals("nothing changed on the server", 0, subs.state.value.revision)
        server.answers.remove("f")
        assertTrue(subs.start("f", "Harbor Laughs"))
        assertTrue("trying again clears the error", subs.state.value.errors.isEmpty())
        server.answer("f", 9)
        advanceUntilIdle()
        assertEquals(9L, subs.state.value.subscribedId("f", null, 0))
    }

    @Test
    fun anAnswerFromBeforeASessionChangeIsDropped() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        subs.start("g", "Late Static")
        launch { subs.unsubscribe(5, "e") }
        advanceUntilIdle()
        // Signed out, or signed in as someone else, while all three are out.
        subs.reset()
        assertEquals(PodcastSubscribing.State(), subs.state.value)
        assertNull(subs.running(5))
        server.answer("f", 7)
        server.fail("g", IOException("gone"))
        server.left(5)
        advanceUntilIdle()
        assertEquals("the last session's answers mark nothing", PodcastSubscribing.State(), subs.state.value)
        // The new session subscribes afresh.
        server.answers.remove("f")
        assertTrue(subs.start("f", "Harbor Laughs"))
        server.answer("f", 11)
        advanceUntilIdle()
        assertEquals(11L, subs.state.value.subscribedId("f", null, 0))
    }

    /**
     * Codex: a row loaded while subscribed (a search, or a chart whose reload failed) must
     * not keep saying Subscribed after the show is unsubscribed here.
     */
    @Test
    fun anUnsubscribeMarksOlderRowsAsNotSubscribed() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        // The row was loaded at revision 0 and the server said: subscribed, show 7.
        assertEquals(7L, subs.state.value.subscribedId("f", 7, 0))
        launch { subs.unsubscribe(7, "f") }
        advanceUntilIdle()
        server.left(7)
        advanceUntilIdle()
        val s = subs.state.value
        assertNull("the old row now offers Subscribe", s.subscribedId("f", 7, 0))
        assertEquals("a row loaded since is the server's word", 7L, s.subscribedId("f", 7, s.revision))
        // Subscribed again here: that newer mark wins on the old row.
        server.answers.remove("f")
        subs.start("f", "Harbor Laughs")
        server.answer("f", 7)
        advanceUntilIdle()
        assertEquals(7L, subs.state.value.subscribedId("f", 7, 0))
    }

    /**
     * The server can give a show id to a new show once the last subscriber of the old
     * one leaves. Unsubscribing show 7 (feed A) while feed B's subscribe is out, which
     * then answers id 7, must not cost B its Subscribed mark: marks go by feed.
     */
    @Test
    fun aReusedShowIdDoesNotOvertakeAnotherFeed() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("b", "Feed B")
        advanceUntilIdle()
        launch { subs.unsubscribe(7, "a") }
        advanceUntilIdle()
        server.left(7)
        advanceUntilIdle()
        server.answer("b", 7)
        advanceUntilIdle()
        assertEquals("B keeps its mark", 7L, subs.state.value.subscribedId("b", null, 0))
    }

    /** Subscribe, unsubscribe, subscribe again to one feed, quickly: it ends Subscribed. */
    @Test
    fun subscribeUnsubscribeSubscribeEndsSubscribed() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        subs.start("f", "Harbor Laughs")
        server.answer("f", 7)
        advanceUntilIdle()
        launch { subs.unsubscribe(7, "f") }
        advanceUntilIdle()
        server.left(7)
        advanceUntilIdle()
        server.answers.remove("f")
        assertTrue(subs.start("f", "Harbor Laughs"))
        server.answer("f", 7)
        advanceUntilIdle()
        val s = subs.state.value
        assertEquals("a row loaded before it all", 7L, s.subscribedId("f", null, 0))
        assertEquals("a row loaded between the unsubscribe and the second subscribe", 7L, s.subscribedId("f", null, 2))
    }

    /** While a feed's unsubscribe runs, Subscribe on it is refused and its rows show it busy. */
    @Test
    fun noSubscribeWhileThatFeedIsLeaving() = runTest {
        val server = SlowServer()
        val subs = owner(server)
        launch { subs.unsubscribe(7, "f") }
        advanceUntilIdle()
        assertTrue(subs.state.value.busy("f"))
        assertFalse("refused while the unsubscribe runs", subs.start("f", "Harbor Laughs"))
        assertTrue("another feed is free", subs.start("g", "Late Static"))
        server.left(7)
        advanceUntilIdle()
        assertFalse(subs.state.value.busy("f"))
        assertTrue("free again once it finished", subs.start("f", "Harbor Laughs"))
        server.answer("g", 8)
        server.answer("f", 9)
        advanceUntilIdle()
        assertEquals(listOf("-7", "g", "f"), server.asked)
    }

    /** An older server's search results carry no subscribed flag: a show subscribed here never flips back to Subscribe. */
    @Test
    fun aRowFromAServerThatCannotSayKeepsTheMark() {
        val s = PodcastSubscribing.State(justSubscribed = mapOf("f" to PodcastSubscribing.Mark(7, 3)), revision = 3)
        assertNull("a server that can say is believed", s.subscribedId("f", null, 5))
        assertEquals(7L, s.subscribedId("f", null, 5, serverKnows = false))
        assertNull("nothing subscribed here: nothing to keep", s.subscribedId("g", null, 5, serverKnows = false))
    }

    @Test
    fun theServersAnswerWinsOverAnOlderMark() {
        val s = PodcastSubscribing.State(justSubscribed = mapOf("f" to PodcastSubscribing.Mark(7, 3)), revision = 3)
        assertEquals("data from before the mark", 7L, s.subscribedId("f", null, 2))
        assertNull("data loaded at or after the mark is the server's word", s.subscribedId("f", null, 3))
        assertEquals(8L, s.subscribedId("f", 8, 4))
        assertEquals("another feed is the server's alone", 4L, s.subscribedId("g", 4, 0))
    }

    @Test
    fun aBlankFeedNeverStarts() = runTest {
        val server = SlowServer()
        assertFalse(owner(server).start("", "No feed"))
        advanceUntilIdle()
        assertTrue(server.asked.isEmpty())
    }
}
