package io.github.pete_builds.vcrx.mobile.ui

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HomeNetworkNavTest {
    @Test
    fun everyHomeNetworkScreenIsRecognisedSoItCanBeLeft() {
        assertTrue(HomeNetworkNav.isHomeNetworkRoute("dlna"))
        assertTrue(HomeNetworkNav.isHomeNetworkRoute("dlna/{udn}/{oid}?title={title}"))
        for (r in listOf(null, "home", "downloads", "dlnafoo", "lma", "lma/show/{id}")) assertFalse(r.toString(), HomeNetworkNav.isHomeNetworkRoute(r))
    }
}
