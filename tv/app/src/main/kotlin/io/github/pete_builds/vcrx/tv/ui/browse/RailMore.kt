package io.github.pete_builds.vcrx.tv.ui.browse

import io.github.pete_builds.vcrx.tv.net.Library

/**
 * Which places the rail keeps under More: podcasts, the audiobook libraries
 * and the Live Music Archive, as the web's top bar does. Kept apart from
 * Compose so the rules have unit tests. With only one of them, it stays in
 * the rail itself: a More holding one thing is a wasted press.
 */
object RailMore {
    const val KEY = "more"

    /** A place under More: its Browse section key and its label. */
    data class Place(val key: String, val label: String, val kind: Kind)

    enum class Kind { Podcasts, Audiobooks, LiveMusic }

    /** The user's More places, in the web's order. */
    fun places(libraries: List<Library>, podcasts: Boolean, liveMusic: Boolean): List<Place> = buildList {
        if (podcasts) add(Place(PODCASTS, "Podcasts", Kind.Podcasts))
        libraries.filter { it.kind == "audiobook" }.forEach { add(Place(librarySection(it.id), it.name, Kind.Audiobooks)) }
        if (liveMusic) add(Place(LIVE_MUSIC, "Live Music", Kind.LiveMusic))
    }

    /** Whether the rail shows More (two or more places) rather than the places themselves. */
    fun grouped(places: List<Place>): Boolean = places.size > 1

    /** The rail entry that reads as selected for [section]: More while one of its places is open. */
    fun railKey(section: String, places: List<Place>): String =
        if (grouped(places) && places.any { it.key == section }) KEY else section

    /** Whether [section] belongs in the rail itself (not under More). */
    fun inRail(section: String, places: List<Place>): Boolean = !grouped(places) || places.none { it.key == section }
}
