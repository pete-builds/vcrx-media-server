package io.github.pete_builds.vcrx.tv.music

import io.github.pete_builds.vcrx.tv.dlna.DlnaEntry
import io.github.pete_builds.vcrx.tv.dlna.DlnaKind
import io.github.pete_builds.vcrx.tv.dlna.DlnaUri
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HomeNetworkQueueTest {
    private fun song(n: Int, seekable: Boolean = true) =
        DlnaEntry.Media("s$n", "Song $n", DlnaKind.Audio, "http://192.168.1.20:8200/MediaItems/$n.mp3", "audio/mpeg", 185_000, "Band", "Live", seekable = seekable)

    @Test
    fun aFoldersSongsQueueFromThePressedOne() {
        val folder = listOf(
            DlnaEntry.Folder("f", "Sub"),
            song(1),
            DlnaEntry.Media("v", "Film", DlnaKind.Video, "http://192.168.1.20:8200/MediaItems/v.mkv"),
            song(2, seekable = false),
            DlnaEntry.Media("x", "No address", DlnaKind.Audio, null),
            song(3),
            // A playlist is never queued: it would hand the player more addresses.
            DlnaEntry.Media("p", "Playlist", DlnaKind.Audio, "http://192.168.1.20:8200/MediaItems/radio.m3u8"),
        )
        val (tracks, at) = HomeNetworkQueue.tracks(folder, folder[3] as DlnaEntry.Media)
        assertEquals(listOf("Song 1", "Song 2", "Song 3"), tracks.map { it.title })
        assertEquals(1, at)
        // Marked for the DLNA client, never resolved against the VCRX server.
        assertTrue(tracks.all { DlnaUri.isMarked(it.stream!!.url) })
        assertEquals("http://192.168.1.20:8200/MediaItems/2.mp3", DlnaUri.target(tracks[1].stream!!.url))
        // The server said no byte ranges for song 2.
        assertFalse(tracks[1].stream!!.seekable)
        assertTrue(tracks[0].stream!!.seekable)
        // Ids VCRX never gives a track, so no listen can open for them.
        assertTrue(tracks.all { it.id < 0 && it.id != LiveMusic.trackId(1) })
        assertEquals("Band", tracks[0].artistName)
        assertEquals(185_000L, tracks[0].durationMs)
    }

    @Test
    fun aHugeFolderStartsAtThePressedSong() {
        val folder = (1..HomeNetworkQueue.MAX + 500).map { song(it) }
        val (tracks, at) = HomeNetworkQueue.tracks(folder, folder[300])
        assertEquals(HomeNetworkQueue.MAX, tracks.size)
        assertEquals(0, at)
        assertEquals("Song 301", tracks[0].title)
    }

    @Test
    fun nothingPlayableIsAnEmptyQueue() {
        val (tracks, at) = HomeNetworkQueue.tracks(listOf(DlnaEntry.Folder("f", "Sub")), song(1))
        assertTrue(tracks.isEmpty())
        assertEquals(0, at)
    }
}
