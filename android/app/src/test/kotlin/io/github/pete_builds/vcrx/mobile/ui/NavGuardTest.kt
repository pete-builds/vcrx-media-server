package io.github.pete_builds.vcrx.mobile.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NavGuardTest {
    @Test
    fun popsOnlyWhileTheScreenIsStillOnTop() {
        var pops = 0
        assertTrue(NavGuard.leaveIfStillOn("show-entry", "show-entry") { pops++ })
        assertEquals(1, pops)
        // The unsubscribe answered after Back: Podcasts is on top now and stays.
        assertFalse(NavGuard.leaveIfStillOn("podcasts-entry", "show-entry") { pops++ })
        assertFalse("an empty back stack", NavGuard.leaveIfStillOn(null, "show-entry") { pops++ })
        assertEquals(1, pops)
    }
}
