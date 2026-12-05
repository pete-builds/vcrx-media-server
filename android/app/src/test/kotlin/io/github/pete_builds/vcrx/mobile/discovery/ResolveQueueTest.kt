package io.github.pete_builds.vcrx.mobile.discovery

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ResolveQueueTest {
    private fun queue(max: Int = 32) = ResolveQueue<String>(max) { it }

    @Test
    fun resolvesOneAtATimeInOrder() {
        val q = queue()
        q.offer("a")
        q.offer("b")
        val a = q.next()!!
        assertEquals("a", a.item)
        assertNull("a second resolve while one runs", q.next())
        assertTrue(q.finish(a.token))
        assertEquals("b", q.next()!!.item)
    }

    @Test
    fun lostWhileWaitingIsNeverResolved() {
        val q = queue()
        q.offer("a")
        q.offer("b")
        q.lost("a")
        assertEquals("b", q.next()!!.item)
        assertEquals(0, q.waiting)
    }

    @Test
    fun lostWhileResolvingIsNotListed() {
        val q = queue()
        q.offer("a")
        val t = q.next()!!
        q.lost("a")
        assertFalse("a result for a service lost meanwhile", q.finish(t.token))
        assertFalse(q.resolving)
        // Found again later, it is resolved and listed as usual.
        q.offer("a")
        val again = q.next()!!
        assertTrue(q.finish(again.token))
    }

    @Test
    fun anotherServiceLostDoesNotDropTheResult() {
        val q = queue()
        q.offer("a")
        val t = q.next()!!
        q.lost("b")
        assertTrue(q.finish(t.token))
    }

    @Test
    fun aResolveThatNeverCallsBackIsGivenUp() {
        val q = queue()
        q.offer("a")
        q.offer("b")
        val a = q.next()!!
        assertTrue(q.timedOut(a.token))
        assertFalse(q.resolving)
        val b = q.next()!!
        assertEquals("b", b.item)
        // a's late answer is dropped and does not end b's resolve.
        assertFalse(q.finish(a.token))
        assertTrue(q.resolving)
        assertFalse("a stale timeout", q.timedOut(a.token))
        assertTrue(q.finish(b.token))
    }

    @Test
    fun aTimeoutAfterTheAnswerDoesNothing() {
        val q = queue()
        q.offer("a")
        q.offer("b")
        val a = q.next()!!
        assertTrue(q.finish(a.token))
        val b = q.next()!!
        assertFalse(q.timedOut(a.token))
        assertTrue(q.resolving)
        assertTrue(q.finish(b.token))
    }

    @Test
    fun boundedAndOneEntryPerName() {
        val q = queue(max = 2)
        assertTrue(q.offer("a"))
        assertTrue(q.offer("a"))
        assertEquals(1, q.waiting)
        assertTrue(q.offer("b"))
        assertFalse("past the cap", q.offer("c"))
        assertEquals(2, q.waiting)
    }

    @Test
    fun aRefusedResolveIsTriedAgainAfterAPause() {
        val q = queue()
        q.offer("a")
        q.offer("b")
        val a = q.next(now = 0)!!
        assertTrue(q.timedOut(a.token))
        // The platform is still busy with a: b is refused, not dropped.
        val b = q.next(now = 10_000)!!
        assertEquals(ResolveQueue.BUSY_PAUSE_MS, q.busy(b.token, now = 10_000))
        assertFalse(q.resolving)
        assertNull("started again before the pause ended", q.next(now = 10_500))
        q.offer("c")
        val again = q.next(now = 11_000)!!
        assertEquals("b, at the front again", "b", again.item)
        assertTrue(q.finish(again.token))
        assertEquals("c", q.next(now = 11_000)!!.item)
    }

    @Test
    fun refusalsAreBounded() {
        val q = queue()
        q.offer("a")
        var now = 0L
        val pauses = mutableListOf<Long>()
        while (true) {
            val t = q.next(now) ?: break
            val pause = q.busy(t.token, now) ?: break
            pauses += pause
            now += pause
        }
        assertEquals(listOf(1_000L, 2_000L, 4_000L, 4_000L, 4_000L), pauses)
        assertEquals("dropped after the last try", 0, q.waiting)
        assertFalse(q.resolving)
    }

    @Test
    fun aRefusedServiceLostMeanwhileIsDropped() {
        val q = queue()
        q.offer("a")
        val t = q.next(now = 0)!!
        q.lost("a")
        assertNull(q.busy(t.token, now = 0))
        assertEquals(0, q.waiting)
        assertNull(q.next(now = 5_000))
    }

    @Test
    fun aStaleRefusalDoesNothing() {
        val q = queue()
        q.offer("a")
        q.offer("b")
        val a = q.next()!!
        assertTrue(q.timedOut(a.token))
        val b = q.next()!!
        assertNull(q.busy(a.token, now = 0))
        assertTrue("b's resolve still runs", q.resolving)
        assertTrue(q.finish(b.token))
    }

    @Test
    fun nothingAfterStop() {
        val q = queue()
        q.offer("a")
        val t = q.next()!!
        q.offer("b")
        q.stop()
        assertFalse(q.finish(t.token))
        assertNull(q.next())
        assertFalse(q.offer("c"))
    }
}
