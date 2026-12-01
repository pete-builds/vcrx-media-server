// Wire types for the Live Music Archive routes in server/api/openapi.yaml
// (/api/v1/lma/...). As in Models.kt, optional fields default so a newer server
// never breaks decoding; a server without the archive never sends any of this
// (User.liveMusicArchive stays false and the app leaves it out).
package io.github.pete_builds.vcrx.mobile.net

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** A band's collection in the archive. [id] is archive.org's collection name. */
@Serializable
data class LmaArtist(
    val id: String,
    val name: String = "",
    val shows: Int = 0,
)

@Serializable
data class LmaArtistsResponse(val artists: List<LmaArtist> = emptyList())

/** A band and the first and last year it has recordings in. */
@Serializable
data class LmaArtistYears(
    val id: String,
    val name: String = "",
    @SerialName("first_year") val firstYear: Int = 0,
    @SerialName("last_year") val lastYear: Int = 0,
)

/** One recording of a night: a date can have several (an audience tape, a soundboard). */
@Serializable
data class LmaRecording(
    val id: String,
    val date: String = "",
    val venue: String = "",
    val location: String = "",
    val source: String = "",
    val rating: Double = 0.0,
)

@Serializable
data class LmaShowsResponse(val shows: List<LmaRecording> = emptyList())

/** One song of a recording, numbered from 1. Its audio only ever comes through VCRX ([streamUrl]). */
@Serializable
data class LmaTrack(
    val n: Int,
    val title: String = "",
    @SerialName("duration_s") val durationS: Double = 0.0,
    @SerialName("stream_url") val streamUrl: String = "",
)

/** One recording with its tracks. */
@Serializable
data class LmaShow(
    val id: String,
    val title: String = "",
    val artist: String = "",
    @SerialName("artist_id") val artistId: String = "",
    val date: String = "",
    val venue: String = "",
    val location: String = "",
    val source: String = "",
    @SerialName("stream_only") val streamOnly: Boolean = false,
    val tracks: List<LmaTrack> = emptyList(),
)

/** A featured band on the front page, with its picture on the server. */
@Serializable
data class LmaFeatured(
    val id: String,
    val name: String = "",
    val shows: Int = 0,
    @SerialName("image_url") val imageUrl: String = "",
)

/** One recording on the front page, with how often it is played. */
@Serializable
data class LmaUpload(
    val id: String,
    val artist: String = "",
    @SerialName("artist_id") val artistId: String = "",
    val date: String = "",
    val venue: String = "",
    val location: String = "",
    /** YYYY-MM-DD, the day it was put in the archive. */
    val added: String = "",
    val plays: Int = 0,
    @SerialName("plays_week") val playsWeek: Int = 0,
    @SerialName("image_url") val imageUrl: String = "",
)

/** GET /api/v1/lma/home: the featured bands and four rows of recordings. */
@Serializable
data class LmaHome(
    val featured: List<LmaFeatured> = emptyList(),
    val recent: List<LmaUpload> = emptyList(),
    @SerialName("popular_week") val popularWeek: List<LmaUpload> = emptyList(),
    @SerialName("all_time") val allTime: List<LmaUpload> = emptyList(),
    val trending: List<LmaUpload> = emptyList(),
)
