package io.github.pete_builds.vcrx.mobile.data

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.yield
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SessionGateTest {
    @Test
    fun aRefreshFromBeforeASwitchPublishesNothing() = runBlocking {
        val gate = SessionGate()
        var me: String? = null
        var kid: Boolean? = null
        // A refresh for the adult: it notes the session, then waits on the server.
        val adultAnswer = CompletableDeferred<Pair<String, Boolean>>()
        val adultRefresh = launch {
            val session = gate.current()
            val (who, isKid) = adultAnswer.await()
            gate.publish(session) {
                me = who
                kid = isKid
            }
        }
        yield()
        // Meanwhile the household switches to the kid, whose own refresh answers first.
        gate.bump()
        val kidSession = gate.current()
        assertTrue(gate.publish(kidSession) {
            me = "kid"
            kid = true
        })
        // The adult's answer arrives late: it must not land.
        adultAnswer.complete("adult" to false)
        adultRefresh.join()
        assertEquals("kid", me)
        assertEquals(true, kid)
    }

    @Test
    fun theGenerationMovesOnEachSwitch() {
        val gate = SessionGate()
        val before = gate.generation.value
        val token = gate.current()
        gate.bump()
        assertEquals(before + 1, gate.generation.value)
        assertFalse(gate.publish(token) { throw AssertionError("stale write") })
        assertTrue(gate.publish(gate.current()) {})
    }
}
