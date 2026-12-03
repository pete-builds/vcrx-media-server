package io.github.pete_builds.vcrx.tv.music

import io.github.pete_builds.vcrx.tv.dlna.DlnaEntry
import io.github.pete_builds.vcrx.tv.dlna.DlnaKind
import io.github.pete_builds.vcrx.tv.dlna.DlnaUri
import io.github.pete_builds.vcrx.tv.net.MusicStream
import io.github.pete_builds.vcrx.tv.net.MusicTrack

/**
 * A folder's songs from another media server on the home network as a play
 * queue for [MusicPlayer]: each address marked for the DLNA client
 * ([DlnaUri]), so it never goes through VCRX's client, and no track id
 * VCRX knows, so no listen opens in Activity. Kept apart from Media3 so the
 * rules have unit tests.
 */
object HomeNetworkQueue {
    /** The most songs one queue holds, counted from the one pressed when a folder has more. */
    const val MAX = 1_000

    /** The playable songs of [entries] as tracks, and where [pressed] sits among them. */
    fun tracks(entries: List<DlnaEntry>, pressed: DlnaEntry.Media): Pair<List<MusicTrack>, Int> {
        var songs = entries.filterIsInstance<DlnaEntry.Media>().filter { it.playable && it.kind == DlnaKind.Audio }
        var at = songs.indexOf(pressed).coerceAtLeast(0)
        if (songs.size > MAX) {
            songs = songs.drop(at).take(MAX)
            at = 0
        }
        val tracks = songs.mapIndexedNotNull { i, s ->
            val marked = s.url?.let { DlnaUri.wrap(it, s.mimeType) } ?: return@mapIndexedNotNull null
            MusicTrack(
                id = trackId(i),
                title = s.title,
                artistName = s.artist,
                albumTitle = s.album,
                durationMs = s.durationMs,
                stream = MusicStream(url = marked, protocol = "progressive", mimeType = s.mimeType, byteRanges = s.seekable),
            )
        }
        return tracks to at.coerceAtMost((tracks.size - 1).coerceAtLeast(0))
    }

    /** Negative and far from Live Music's ids, so it never matches a library track's. */
    fun trackId(i: Int): Long = -(i + 1L) - (1L shl 40)
}
