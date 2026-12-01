package io.github.pete_builds.vcrx.mobile.net

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** Live Music Archive payloads as openapi.yaml describes them, missing and unknown fields included. */
class LmaModelsTest {
    private val json = ApiJson

    @Test
    fun meFlag() {
        val on = json.decodeFromString(User.serializer(), """{"id":1,"username":"a","live_music_archive":true}""")
        assertTrue(on.liveMusicArchive)
        // An older server says nothing: the app leaves Live Music out.
        assertFalse(json.decodeFromString(User.serializer(), """{"id":1,"username":"a"}""").liveMusicArchive)
    }

    @Test
    fun artistsYearsAndShows() {
        val a = json.decodeFromString(LmaArtistsResponse.serializer(), """{"artists":[{"id":"ExampleBand","name":"The Example Band","shows":2210,"newer":1}]}""")
        assertEquals(2210, a.artists.single().shows)
        val y = json.decodeFromString(LmaArtistYears.serializer(), """{"id":"ExampleBand","name":"The Example Band","first_year":1965,"last_year":1995}""")
        assertEquals(1965, y.firstYear)
        assertEquals(1995, y.lastYear)
        val s = json.decodeFromString(LmaShowsResponse.serializer(), """{"shows":[{"id":"x1","date":"1977-05-08","venue":"Harbor Hall","location":"Port Town","source":"SBD","rating":4.8},{"id":"x2","date":"1977-05-09"}]}""")
        assertEquals(4.8, s.shows[0].rating, 0.0)
        assertEquals("", s.shows[1].venue)
    }

    @Test
    fun showWithTracks() {
        val body = """
            {"id":"x1","title":"Live at Harbor Hall","artist":"The Example Band","artist_id":"ExampleBand","date":"1977-05-08",
             "venue":"Harbor Hall","location":"Port Town","source":"SBD","stream_only":true,
             "tracks":[{"n":1,"title":"Opener","duration_s":312.4,"stream_url":"/api/v1/lma/shows/x1/tracks/1/stream"},{"n":2}]}
        """.trimIndent()
        val show = json.decodeFromString(LmaShow.serializer(), body)
        assertTrue(show.streamOnly)
        assertEquals("ExampleBand", show.artistId)
        assertEquals(312.4, show.tracks[0].durationS, 0.0)
        assertEquals("/api/v1/lma/shows/x1/tracks/1/stream", show.tracks[0].streamUrl)
        assertEquals("", show.tracks[1].streamUrl)
    }

    @Test
    fun frontPage() {
        val body = """
            {"featured":[{"id":"ExampleBand","name":"The Example Band","shows":12,"image_url":"/api/v1/lma/img/ExampleBand"}],
             "recent":[{"id":"x1","artist":"The Example Band","artist_id":"ExampleBand","date":"1977-05-08","venue":"Harbor Hall",
               "location":"Port Town","added":"2026-12-01","plays":3,"plays_week":3,"image_url":"/api/v1/lma/img/x1"}],
             "popular_week":[],"all_time":[],"trending":[{"id":"y1"}],"something_newer":true}
        """.trimIndent()
        val h = json.decodeFromString(LmaHome.serializer(), body)
        assertEquals("/api/v1/lma/img/ExampleBand", h.featured.single().imageUrl)
        assertEquals(3, h.recent.single().playsWeek)
        assertEquals("2026-12-01", h.recent.single().added)
        assertTrue(h.popularWeek.isEmpty())
        assertEquals("", h.trending.single().imageUrl)
    }
}
