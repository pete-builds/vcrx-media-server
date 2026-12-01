package io.github.pete_builds.vcrx.mobile.net

// The Live Music Archive routes, as extensions so the screens live in their
// own files, as MusicApi does. Every id is archive.org's and goes in as a
// path segment, and the search words as a query parameter, so nothing typed
// can change which route is asked for.

private fun ServerApi.lmaGet(vararg segments: String, query: Pair<String, String>? = null): okhttp3.Request {
    val b = url("/api/v1/lma").newBuilder()
    segments.forEach { b.addPathSegment(it) }
    query?.let { (k, v) -> b.addQueryParameter(k, v) }
    return okhttp3.Request.Builder().url(b.build()).build()
}

/** Bands whose name has every word of [q], the most listened to first. */
suspend fun ServerApi.lmaArtists(q: String): List<LmaArtist> =
    send(lmaGet("artists", query = "q" to q), LmaArtistsResponse.serializer()).artists

suspend fun ServerApi.lmaArtist(artistId: String): LmaArtistYears =
    send(lmaGet("artists", artistId), LmaArtistYears.serializer())

/** A band's recordings in one year, in date order. */
suspend fun ServerApi.lmaShows(artistId: String, year: Int): List<LmaRecording> =
    send(lmaGet("artists", artistId, "shows", query = "year" to year.toString()), LmaShowsResponse.serializer()).shows

suspend fun ServerApi.lmaShow(showId: String): LmaShow =
    send(lmaGet("shows", showId), LmaShow.serializer())

/** The front page: featured bands, their new, popular and all-time recordings, and other bands trending. */
suspend fun ServerApi.lmaHome(): LmaHome = send(lmaGet("home"), LmaHome.serializer())
