package io.github.pete_builds.vcrx.mobile.auto

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class DlnaBrowseIdTest {
    @Test
    fun aHomeNetworkFilesIdCarriesItsAddressAndIsCheckedWhenReadBack() {
        val id = BrowseId.dlnaTrack("http://192.168.1.20:8200/MediaItems/1.mp3")
        assertEquals("dlna:http://192.168.1.20:8200/MediaItems/1.mp3", id)
        assertEquals(BrowseId.DlnaTrack("http://192.168.1.20:8200/MediaItems/1.mp3"), BrowseId.parse(id))
        assertEquals(AudioKind.Music, BrowseId.audioKind(id))
        // Any controller can send an id (Android Auto, another app): one that is
        // not a LAN address never becomes something to play.
        for (bad in listOf(
            "dlna:http://8.8.8.8/x.mp3",
            "dlna:http://127.0.0.1:3750/api/v1/me",
            "dlna:https://192.168.1.20/x.mp3",
            "dlna:file:///sdcard/Music/x.mp3",
            "dlna:content://media/external/audio/1",
            "dlna:",
            "dlna:http://nas.local/x.mp3",
        )) {
            assertNull(bad, BrowseId.parse(bad))
        }
    }
}
