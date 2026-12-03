package io.github.pete_builds.vcrx.mobile.data

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Which session the app acts for, as a number that moves on at every sign-in,
 * profile switch and sign-out. A refresh notes it before asking the server and
 * publishes what it learnt (who this is, whether a kid) only if it is still
 * the same session, so an answer about the previous person can never land
 * after a switch (a slow refresh for an adult must not mark a kid an adult).
 * Players watch [generation] to stop what the previous session was playing.
 */
class SessionGate {
    private val gen = MutableStateFlow(0L)
    val generation: StateFlow<Long> = gen.asStateFlow()

    fun current(): Long = gen.value

    /** A new session: every refresh started before this is stale. */
    @Synchronized
    fun bump() {
        gen.value = gen.value + 1
    }

    /** Runs [write] and returns true when [token] is still the current session; otherwise does nothing. */
    @Synchronized
    fun publish(token: Long, write: () -> Unit): Boolean {
        if (gen.value != token) return false
        write()
        return true
    }
}
