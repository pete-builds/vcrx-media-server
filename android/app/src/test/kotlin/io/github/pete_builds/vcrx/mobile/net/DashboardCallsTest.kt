package io.github.pete_builds.vcrx.mobile.net

import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** The dashboards' calls: what they ask for, and how an older server's answer reads. */
class DashboardCallsTest {
    /** A server that answers every request with [code] and [body], and notes the URLs asked for. */
    private class Answering(private val code: Int, private val body: String) {
        val asked = mutableListOf<okhttp3.HttpUrl>()
        val api = ServerApi(
            OkHttpClient.Builder().addInterceptor { chain ->
                asked += chain.request().url
                Response.Builder()
                    .request(chain.request())
                    .protocol(Protocol.HTTP_1_1)
                    .code(code)
                    .message("x")
                    .body(body.toResponseBody("application/json".toMediaType()))
                    .build()
            }.build(),
            { "http://192.168.1.20:3750" },
            ApiJson,
            { "token" },
        ) {}
    }

    @Test
    fun continueListeningFromAServerWithoutItIsEmpty() {
        val old = Answering(404, """{"error":"not_found","message":"Not found."}""")
        assertEquals(emptyList<PodcastEpisode>(), runBlocking { old.api.podcastContinue() })
        assertEquals("/api/v1/podcasts/continue", old.asked.single().encodedPath)
    }

    @Test
    fun continueListeningFailingForAnyOtherReasonSaysSo() {
        val broken = Answering(500, """{"error":"internal","message":"Something broke."}""")
        val thrown = runCatching { runBlocking { broken.api.podcastContinue() } }.exceptionOrNull()
        assertTrue("got $thrown", thrown is ApiException)
    }

    @Test
    fun continueListeningReadsTheEpisodes() {
        val now = Answering(200, """{"episodes":[{"id":11,"podcast_id":3,"title":"Two","position_seconds":42.5}]}""")
        val got = runBlocking { now.api.podcastContinue() }
        assertEquals(42.5, got.single().positionSeconds, 0.0)
    }

    @Test
    fun aSeriesRowAsksForThatSeriesOnlyAndAFewBooks() {
        val server = Answering(200, """{"books":[],"total":0,"authors":[],"series":[]}""")
        runBlocking { server.api.audiobooksBy(4, series = "Rivers & Roads #1", sort = "series", limit = 20) }
        val u = server.asked.single()
        assertEquals("/api/v1/audiobooks/libraries/4/books", u.encodedPath)
        assertEquals("Rivers & Roads #1", u.queryParameter("series"))
        assertEquals(null, u.queryParameter("author"))
        assertEquals("20", u.queryParameter("limit"))
        assertEquals("series", u.queryParameter("sort"))
    }
}
