package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.net.LmaArtistYears
import io.github.pete_builds.vcrx.mobile.net.LmaHome
import io.github.pete_builds.vcrx.mobile.net.LmaRecording
import io.github.pete_builds.vcrx.mobile.net.LmaUpload

/**
 * The rules of the Live Music Archive screens, as the TV has them
 * (tv/.../music/LiveMusic.kt), kept apart from Compose so they have unit
 * tests: the front page's rows, a band's years, a year's nights, and labels.
 */
object LiveMusic {
    /** A row of the front page: its id, its title, and what each card says under the band. */
    data class HomeRow(val id: String, val title: String, val uploads: List<LmaUpload>, val note: (LmaUpload) -> String)

    /** The front page's rows of recordings in order, as the web and the TV show them; empty rows left out. */
    fun homeRows(h: LmaHome): List<HomeRow> = listOf(
        HomeRow("recent", "New uploads", h.recent) { "Added ${shortDate(it.added)}" },
        HomeRow("popular_week", "Popular this week", h.popularWeek) { "${plays(it.playsWeek)} this week" },
        HomeRow("all_time", "Most played of all time", h.allTime) { "${plays(it.plays)} plays" },
        HomeRow("trending", "Other bands trending this week", h.trending) { "${plays(it.playsWeek)} this week" },
    ).filter { it.uploads.isNotEmpty() }

    /** "1.4M", "36K", "1,204". */
    fun plays(n: Int): String = when {
        n >= 1_000_000 -> String.format(java.util.Locale.ROOT, "%.1fM", n / 1_000_000.0)
        n >= 10_000 -> "${(n + 500) / 1000}K"
        else -> String.format(java.util.Locale.US, "%,d", n.coerceAtLeast(0))
    }

    /** "Dec 1, 2026" for "2026-12-01"; anything else as it came. */
    fun shortDate(ymd: String): String {
        val d = runCatching { java.time.LocalDate.parse(ymd) }.getOrNull() ?: return ymd
        return d.format(java.time.format.DateTimeFormatter.ofPattern("MMM d, yyyy", java.util.Locale.US))
    }

    /** "1977-05-08 · Harbor Hall", or whichever of the two there is. */
    fun night(date: String, venue: String): String = listOf(date, venue).filter { it.isNotBlank() }.joinToString(" · ")

    /** A band's years, the latest first. */
    fun years(a: LmaArtistYears): List<Int> =
        if (a.firstYear <= 0 || a.lastYear < a.firstYear) emptyList() else (a.lastYear downTo a.firstYear).toList()

    /** The year to open on: [wanted] when the band has it, else its latest. */
    fun pickYear(a: LmaArtistYears, wanted: Int?): Int? = years(a).let { all -> wanted?.takeIf { it in all } ?: all.firstOrNull() }

    /** A night and its recordings; [key] is unique within a year. */
    data class Night(val key: String, val date: String, val venue: String, val location: String, val recordings: List<LmaRecording>)

    /** A year's recordings grouped by date in the server's order; an undated one is a night of its own. */
    fun nights(recordings: List<LmaRecording>): List<Night> =
        recordings.groupBy { if (it.date.isBlank()) "id:${it.id}" else "date:${it.date}" }.map { (key, recs) ->
            Night(key, recs.first().date, recs.first().venue, recs.first().location, recs)
        }

    /** A night's heading, or "Undated". */
    fun heading(n: Night): String = listOf(night(n.date, n.venue), n.location).filter { it.isNotBlank() }.joinToString(" · ").ifEmpty { "Undated" }

    /** [r]'s own venue when it is not its night's (case and spacing aside). */
    fun venueNote(n: Night, r: LmaRecording): String? {
        fun squash(s: String) = s.trim().replace(Regex("\\s+"), " ")
        return squash(r.venue).takeIf { it.isNotEmpty() && !it.equals(squash(n.venue), ignoreCase = true) }
    }

    /** "4.5 ★", or nothing for an unrated recording. */
    fun rating(r: LmaRecording): String? = if (r.rating > 0) String.format(java.util.Locale.ROOT, "%.1f ★", r.rating) else null

    /** "1 recording", "1,204 recordings". */
    fun recordingCount(n: Int): String = if (n == 1) "1 recording" else String.format(java.util.Locale.US, "%,d recordings", n)
}
