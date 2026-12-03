package io.github.pete_builds.vcrx.mobile.ui

/**
 * Leaving a screen when something it started finishes later (an unsubscribe answered
 * after the person already pressed Back). By then another screen may be on top, or the
 * old one may be mid exit animation, and popping would take that other screen away too.
 */
object NavGuard {
    /**
     * Pops with [pop] only if the back stack's current entry ([currentEntryId]) is still
     * the screen's own ([ownEntryId]); otherwise the person has moved on and nothing
     * happens. Returns whether it popped.
     */
    fun leaveIfStillOn(currentEntryId: String?, ownEntryId: String, pop: () -> Unit): Boolean {
        if (currentEntryId != ownEntryId) return false
        pop()
        return true
    }
}
