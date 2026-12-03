package io.github.pete_builds.vcrx.tv.music

import io.github.pete_builds.vcrx.tv.net.LmaArtistYears
import io.github.pete_builds.vcrx.tv.net.LmaHome
import io.github.pete_builds.vcrx.tv.net.LmaRecording
import io.github.pete_builds.vcrx.tv.net.LmaShow
import io.github.pete_builds.vcrx.tv.net.LmaUpload
import io.github.pete_builds.vcrx.tv.net.MusicStream
import io.github.pete_builds.vcrx.tv.net.MusicTrack

/**
 * The rules of the Live Music Archive screens, kept apart from Compose and
 * Media3 so they are plain Kotlin with unit tests: how a recording becomes a
 * play queue, which years a band offers, and how a year's recordings group
 * into nights. As on the web, these tracks are not listens in Activity, which
 * counts this server's own library only.
 */
object LiveMusic {
    /**
     * A queue entry's id for track [n] of a recording. Negative, so it never
     * matches a library track's id in the queue or on the show page.
     */
    fun trackId(n: Int): Long = -n.toLong()

    /**
     * Whether a track that starts opens a listen in Activity: only a library
     * track does, never a podcast episode, a Live Music recording or a file
     * from another media server on the home network, which the server would
     * refuse (or never hear of). MusicPlayer asks this on every track change.
     */
    fun opensListen(playingEpisode: Boolean, liveShow: String?, homeNetwork: Boolean = false): Boolean =
        !playingEpisode && liveShow == null && !homeNetwork

    /** The recording as a play queue, in its own order. Tracks without audio are left out. */
    fun tracks(show: LmaShow): List<MusicTrack> {
        val night = night(show.date, show.venue)
        return show.tracks.filter { it.streamUrl.isNotEmpty() }.map { t ->
            MusicTrack(
                id = trackId(t.n),
                title = t.title.ifEmpty { "Track ${t.n}" },
                artistName = show.artist,
                albumTitle = night,
                durationMs = t.durationS.takeIf { it > 0 }?.let { (it * 1000).toLong() },
                // archive.org's MP3 copy, passed through with byte ranges, so it seeks in place.
                stream = MusicStream(url = t.streamUrl, protocol = "progressive", mimeType = "audio/mpeg"),
            )
        }
    }

    /** Where track [n] sits in [tracks]'s queue, or the top when it is not there. */
    fun startIndex(show: LmaShow, n: Int): Int =
        tracks(show).indexOfFirst { it.id == trackId(n) }.coerceAtLeast(0)

    /** "1977-05-08 · Harbor Hall", or whichever of the two there is. */
    fun night(date: String, venue: String): String = listOf(date, venue).filter { it.isNotBlank() }.joinToString(" · ")

    /** A band's years, the latest first. Empty when the server gave none. */
    fun years(a: LmaArtistYears): List<Int> =
        if (a.firstYear <= 0 || a.lastYear < a.firstYear) emptyList() else (a.lastYear downTo a.firstYear).toList()

    /** The year to open on: [wanted] when the band has it, else its latest. */
    fun pickYear(a: LmaArtistYears, wanted: Int?): Int? {
        val all = years(a)
        return wanted?.takeIf { it in all } ?: all.firstOrNull()
    }

    /** A night and its recordings, as the server listed them. [key] is unique within a year. */
    data class Night(val key: String, val date: String, val venue: String, val location: String, val recordings: List<LmaRecording>)

    /**
     * A year's recordings grouped by date, in the server's (date) order, as
     * the web groups them. Grouping by venue too would split one night
     * whenever tapers spell the hall differently; a recording whose venue
     * differs from its night's says so on its own row ([venueNote]). An
     * undated recording is a night of its own, since nothing ties it to another.
     */
    fun nights(recordings: List<LmaRecording>): List<Night> =
        recordings.groupBy { if (it.date.isBlank()) "id:${it.id}" else "date:${it.date}" }.map { (key, recs) ->
            Night(key, recs.first().date, recs.first().venue, recs.first().location, recs)
        }

    /** A night's heading: "1977-05-08 · Harbor Hall · Port Town", or "Undated" when archive.org gave none of them. */
    fun heading(n: Night): String =
        listOf(night(n.date, n.venue), n.location).filter { it.isNotBlank() }.joinToString(" · ").ifEmpty { "Undated" }

    /** [r]'s own venue when it is not the one its night is headed with (case and spacing aside). */
    fun venueNote(night: Night, r: LmaRecording): String? {
        val own = squash(r.venue)
        return own.takeIf { it.isNotEmpty() && !it.equals(squash(night.venue), ignoreCase = true) }
    }

    private fun squash(s: String): String = s.trim().replace(Regex("\\s+"), " ")

    /** "4.5 ★", or nothing for an unrated recording. */
    fun rating(r: LmaRecording): String? =
        if (r.rating > 0) String.format(java.util.Locale.ROOT, "%.1f ★", r.rating) else null

    /** A row of the front page: its id (for focus memory), its title, and what each card says under the band. */
    data class HomeRow(val id: String, val title: String, val uploads: List<LmaUpload>, val note: (LmaUpload) -> String)

    /** The front page's rows of recordings in order, as the web shows them; empty rows left out. */
    fun homeRows(h: LmaHome): List<HomeRow> = listOf(
        HomeRow("recent", "New uploads", h.recent) { "Added ${shortDate(it.added)}" },
        HomeRow("popular_week", "Popular this week", h.popularWeek) { "${plays(it.playsWeek)} this week" },
        HomeRow("all_time", "Most played of all time", h.allTime) { "${plays(it.plays)} plays" },
        HomeRow("trending", "Other bands trending this week", h.trending) { "${plays(it.playsWeek)} this week" },
    ).filter { it.uploads.isNotEmpty() }

    /** "1.4M", "36K", "1,204": a play count that fits under a card. */
    fun plays(n: Int): String = when {
        n >= 1_000_000 -> String.format(java.util.Locale.ROOT, "%.1fM", n / 1_000_000.0)
        n >= 10_000 -> "${(n + 500) / 1000}K"
        else -> String.format(java.util.Locale.US, "%,d", n.coerceAtLeast(0))
    }

    /** "Dec 1, 2026" for "2026-12-01", as the web says it; anything else as it came. */
    fun shortDate(ymd: String): String {
        val d = runCatching { java.time.LocalDate.parse(ymd) }.getOrNull() ?: return ymd
        return d.format(java.time.format.DateTimeFormatter.ofPattern("MMM d, yyyy", java.util.Locale.US))
    }

    /** A recording's line under its band: "1977-05-08 · Harbor Hall". */
    fun uploadLine(u: LmaUpload): String = night(u.date, u.venue)

    /** "1 recording", "1,204 recordings". */
    fun recordingCount(n: Int): String =
        if (n == 1) "1 recording" else String.format(java.util.Locale.US, "%,d recordings", n)
}
