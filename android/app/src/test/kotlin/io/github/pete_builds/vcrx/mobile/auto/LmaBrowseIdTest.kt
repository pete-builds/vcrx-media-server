package io.github.pete_builds.vcrx.mobile.auto

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** The Live Music Archive's play ids: made and read back, and nothing else read as one. */
class LmaBrowseIdTest {
    @Test
    fun roundTrip() {
        val id = BrowseId.lmaTrack("band1977-05-08.sbd.hicks", 4)
        assertEquals("lma:band1977-05-08.sbd.hicks/track:4", id)
        assertEquals(BrowseId.LmaTrack("band1977-05-08.sbd.hicks", 4), BrowseId.parse(id))
    }

    @Test
    fun onlyArchiveIdentifiers() {
        for (bad in listOf("lma:/track:1", "lma:-x/track:1", "lma:a b/track:1", "lma:a/b/track:1", "lma:a/track:", "lma:a/track:x", "lma:a/track:12345")) {
            assertNull(bad, BrowseId.parse(bad))
        }
    }

    @Test
    fun playsAsMusicWithNoBookOrEpisodeRules() {
        // Parsed as a Live Music track first: an id nothing reads would count as music too.
        val id = BrowseId.lmaTrack("x1", 1)
        assertEquals(BrowseId.LmaTrack("x1", 1), BrowseId.parse(id))
        assertEquals(AudioKind.Music, BrowseId.audioKind(id))
    }
}
