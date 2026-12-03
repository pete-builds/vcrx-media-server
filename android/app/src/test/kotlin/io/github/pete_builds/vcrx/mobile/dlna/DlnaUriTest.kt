package io.github.pete_builds.vcrx.mobile.dlna

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DlnaUriTest {
    @Test
    fun onlyLanAddressesAreMarkedAndOpened() {
        val marked = DlnaUri.wrap("http://192.168.1.20:8200/MediaItems/2.mkv")!!
        assertEquals("dlna+http://192.168.1.20:8200/MediaItems/2.mkv", marked)
        assertTrue(DlnaUri.isMarked(marked))
        assertEquals("http://192.168.1.20:8200/MediaItems/2.mkv", DlnaUri.target(marked))
        assertNull(DlnaUri.wrap("http://8.8.8.8/x.mp4"))
        assertNull(DlnaUri.wrap("https://192.168.1.20/x.mp4"))
        // A marked address made some other way is checked again when it is opened.
        assertNull(DlnaUri.target("dlna+http://127.0.0.1:3750/api/v1/me"))
        assertNull(DlnaUri.target("dlna+http://8.8.8.8/x"))
        assertNull(DlnaUri.target("dlna+https://192.168.1.20/x"))
        assertNull(DlnaUri.target("dlna+file:///sdcard/x"))
        assertTrue(DlnaUri.isMarked("dlna+file:///sdcard/x"))
        // The app's own addresses are not marked, so they go the usual way.
        assertFalse(DlnaUri.isMarked("http://192.168.1.20:3750/api/v1/versions/3/file"))
        assertNull(DlnaUri.unwrap("http://192.168.1.20:3750/x"))
    }
}
