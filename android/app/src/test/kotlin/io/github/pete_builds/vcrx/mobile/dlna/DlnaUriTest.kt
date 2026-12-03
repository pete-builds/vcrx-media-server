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

    @Test
    fun everyMarkedAddressGoesTheDlnaWayAndOnlyThose() {
        // The player builds a DLNA item as one progressive file on the DLNA-only source;
        // a marked address never reaches the app's usual sources, even an invalid one.
        assertEquals(DlnaUri.Route.Dlna, DlnaUri.route("dlna+http://192.168.1.20:8200/MediaItems/2.mkv"))
        assertEquals(DlnaUri.Route.Dlna, DlnaUri.route("dlna+http://8.8.8.8/x"))
        assertEquals(DlnaUri.Route.Dlna, DlnaUri.route("DLNA+file:///sdcard/x"))
        assertEquals(DlnaUri.Route.Normal, DlnaUri.route("http://192.168.1.20:3750/api/v1/versions/3/file"))
        assertEquals(DlnaUri.Route.Normal, DlnaUri.route("http://offline.invalid/download/x"))
    }

    @Test
    fun playlistsAreRefusedForDlnaItems() {
        for ((url, mime) in listOf(
            "http://192.168.1.20:8200/media/film.m3u8" to null,
            "http://192.168.1.20:8200/media/FILM.M3U8?x=1" to null,
            "http://192.168.1.20:8200/media/list.m3u" to null,
            "http://192.168.1.20:8200/media/film.mpd" to null,
            "http://192.168.1.20:8200/media/film.ism/Manifest" to null,
            "http://192.168.1.20:8200/stream?format=m3u8-aapl" to null,
            "http://192.168.1.20:8200/stream" to "application/x-mpegURL",
            "http://192.168.1.20:8200/stream" to "application/vnd.apple.mpegurl; charset=utf-8",
            "http://192.168.1.20:8200/stream" to "application/dash+xml",
        )) {
            assertNull("$url $mime", DlnaUri.wrap(url, mime))
        }
        // Marked some other way, the DLNA source still refuses to open it.
        assertNull(DlnaUri.target("dlna+http://192.168.1.20:8200/media/film.m3u8"))
        assertEquals("dlna+http://192.168.1.20:8200/media/film.mkv", DlnaUri.wrap("http://192.168.1.20:8200/media/film.mkv", "video/x-matroska"))
    }
}
