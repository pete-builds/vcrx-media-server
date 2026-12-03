package io.github.pete_builds.vcrx.mobile.dlna

import java.io.IOException
import java.net.InetAddress
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.ResponseBody
import okhttp3.ResponseBody.Companion.asResponseBody
import okio.Buffer

/**
 * Talks to media servers on the home network. Its own OkHttp client, never
 * the app's: no VCRX sign-in, no VCRX header (not even the app's User-Agent),
 * no cookies, no cache, and no redirects, so a device cannot send the app on
 * to another address. Every address is checked by [allow] before it is
 * asked, every request has a time limit, and every answer a size limit.
 */
class DlnaClient(
    private val http: OkHttpClient = httpClient(),
    private val allow: (HttpUrl) -> Boolean = LanHosts::allowed,
    /** The longest one description or Browse may take, start to end. */
    private val callTimeoutS: Long = CALL_TIMEOUT_S,
) {
    /** The description at [location], when it is a media server with a ContentDirectory. */
    suspend fun describe(location: HttpUrl): DlnaDevice? = withContext(Dispatchers.IO) {
        if (!allow(location)) throw DlnaException("Not a home network address.")
        val request = Request.Builder().url(location).get().build()
        val xml = fetch(request, MAX_DESCRIPTION)
        DeviceDescription.parse(xml, location, allow)
    }

    /** One page of [objectId]'s children: at most [count] from [start]. */
    suspend fun browse(device: DlnaDevice, objectId: String, start: Int, count: Int = BrowsePaging.PAGE_SIZE): BrowsePage =
        withContext(Dispatchers.IO) {
            val control = device.controlUrl.toHttpUrlOrNull()?.takeIf(allow) ?: throw DlnaException("Not a home network address.")
            val body = ContentDirectory.browseBody(device.serviceType, objectId, start, count)
            val request = Request.Builder()
                .url(control)
                .header("SOAPACTION", ContentDirectory.soapAction(device.serviceType))
                .post(body.toRequestBody(SOAP_TYPE))
                .build()
            // A SOAP fault arrives as a 500 with its reason in the body, so the body is read either way.
            val xml = fetch(request, MAX_BROWSE, acceptFault = true)
            ContentDirectory.parseResponse(xml, control, allow)
        }

    private fun fetch(request: Request, max: Long, acceptFault: Boolean = false): String {
        val call = http.newCall(request)
        call.timeout().timeout(callTimeoutS, TimeUnit.SECONDS)
        try {
            call.execute().use { response ->
                val ok = response.code == 200 || (acceptFault && response.code == 500)
                if (!ok) throw DlnaException("The device answered ${response.code}.")
                val body = response.body
                return readCapped(body, max)
            }
        } catch (e: DlnaException) {
            throw e
        } catch (e: IOException) {
            throw DlnaException("The device did not answer.", e)
        }
    }

    companion object {
        const val MAX_DESCRIPTION = 256L * 1024
        const val MAX_BROWSE = 1L * 1024 * 1024

        /** Artwork and icons: a device that sends more than this for one picture is refused. */
        const val MAX_IMAGE = 8L * 1024 * 1024
        const val CALL_TIMEOUT_S = 20L

        /** What DLNA clients commonly send; it names neither VCRX nor this device. */
        const val USER_AGENT = "UPnP/1.0 DLNADOC/1.50"
        private val SOAP_TYPE = "text/xml; charset=\"utf-8\"".toMediaType()

        /**
         * The client for DLNA: time limits on connecting and on each read (no
         * limit on a whole call, which would cut a film short; [fetch] sets one
         * per request), no redirects, and the plain User-Agent above.
         */
        fun httpClient(): OkHttpClient = OkHttpClient.Builder()
            .followRedirects(false)
            .followSslRedirects(false)
            .connectTimeout(4, TimeUnit.SECONDS)
            .readTimeout(15, TimeUnit.SECONDS)
            .writeTimeout(15, TimeUnit.SECONDS)
            .addInterceptor { chain -> chain.proceed(chain.request().newBuilder().header("User-Agent", USER_AGENT).build()) }
            .build()

        /** [base] for pictures: each answer over [MAX_IMAGE] fails rather than filling memory. */
        fun imageClient(base: OkHttpClient): OkHttpClient = base.newBuilder()
            .addInterceptor { chain ->
                val response = chain.proceed(chain.request())
                val length = response.body.contentLength()
                if (length > MAX_IMAGE) {
                    response.close()
                    throw IOException("Picture too large")
                }
                val bytes = readCappedBytes(response.body, MAX_IMAGE)
                response.newBuilder().body(bytes.asResponseBody(response.body.contentType(), bytes.size)).build()
            }
            .build()

        /** The body as UTF-8, failing once it passes [max] bytes whatever Content-Length said. */
        fun readCapped(body: ResponseBody, max: Long): String = readCappedBytes(body, max).readUtf8()

        private fun readCappedBytes(body: ResponseBody, max: Long): Buffer {
            val buffer = Buffer()
            body.use {
                val source = it.source()
                while (true) {
                    val n = source.read(buffer, 8192)
                    if (n == -1L) break
                    if (buffer.size > max) throw DlnaException("The device sent more than this app reads.")
                }
            }
            return buffer
        }
    }
}

/** What the Home network page shows: searching, the servers found, or why none could be. */
sealed interface DlnaSearchState {
    data object Idle : DlnaSearchState

    data object Searching : DlnaSearchState

    data class Found(val servers: List<DlnaDevice>) : DlnaSearchState

    data class Failed(val message: String) : DlnaSearchState
}

/**
 * The media servers on the home network, found on request and kept for the
 * app's session so a folder screen can find its server again. VCRX itself is
 * left out when it is the server this app is signed in to ([isVcrxItself]):
 * its libraries are already in the app.
 */
class DlnaHome(
    private val serverUrl: () -> String?,
    val client: DlnaClient = DlnaClient(),
    private val searcher: () -> SsdpSearcher = { SsdpSearcher() },
) {
    private val state = MutableStateFlow<DlnaSearchState>(DlnaSearchState.Idle)
    val search: StateFlow<DlnaSearchState> = state.asStateFlow()

    /** A server found by the last search, by its UDN. */
    fun server(udn: String): DlnaDevice? = (state.value as? DlnaSearchState.Found)?.servers?.firstOrNull { it.udn == udn }

    /**
     * Searches the network: about three seconds of SSDP, then each server's
     * description. A search cut short (the screen left mid-search) goes back
     * to [DlnaSearchState.Idle], so the next visit searches again rather than
     * showing a search that will never finish.
     */
    suspend fun refresh() {
        state.value = DlnaSearchState.Searching
        state.value = try {
            DlnaSearchState.Found(find())
        } catch (e: kotlinx.coroutines.CancellationException) {
            state.value = DlnaSearchState.Idle
            throw e
        } catch (e: Exception) {
            DlnaSearchState.Failed(e.message ?: "The search could not run.")
        }
    }

    private suspend fun find(): List<DlnaDevice> = coroutineScope {
        val answers = withContext(Dispatchers.IO) { searcher().search() }
        val self = withContext(Dispatchers.IO) { selfAddresses(serverUrl()) }
        answers.map { (location, reply) ->
            async {
                val device = runCatching { client.describe(location) }.getOrNull() ?: return@async null
                device.takeUnless { isVcrxItself(it, reply, self) }
            }
        }.awaitAll().filterNotNull().distinctBy { it.udn }.sortedBy { it.friendlyName.lowercase() }
    }

    companion object {
        /**
         * True when [device] is VCRX's own DLNA server on the host this app is
         * signed in to: its address is one of [selfAddresses] and it says it is
         * VCRX (the SERVER line VCRX sends, or VCRX as the manufacturer). A
         * VCRX on another host, someone else's, still shows.
         */
        fun isVcrxItself(device: DlnaDevice, reply: SsdpReply, selfAddresses: Set<String>): Boolean {
            val host = device.location.toHttpUrlOrNull()?.host ?: return false
            if (selfAddresses.none { Ssdp.sameHost(host, it) }) return false
            return Regex("(^|\\s)VCRX/").containsMatchIn(reply.server) || device.manufacturer == "VCRX"
        }

        /**
         * The signed-in server's addresses: its host when that is an address,
         * else what the name resolves to (the app looks it up to connect anyway).
         */
        fun selfAddresses(serverUrl: String?): Set<String> {
            val host = serverUrl?.toHttpUrlOrNull()?.host ?: return emptySet()
            if (LanHosts.ipv4(host) != null || LanHosts.ipv6(host) != null) return setOf(host)
            return runCatching { InetAddress.getAllByName(host).mapNotNull { it.hostAddress } }.getOrDefault(emptyList()).toSet() + host
        }
    }
}
