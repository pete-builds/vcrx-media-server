package io.github.pete_builds.vcrx.mobile.dlna

import java.io.IOException
import java.net.InetSocketAddress
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.yield
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.Request
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/**
 * The real client against a fake media server on 127.0.0.1: SSDP, the
 * description and Browse, and what the client sends and refuses. Loopback is
 * never a LAN address ([LanHosts]), so these tests allow 127.0.0.1 only, by
 * passing their own address check; the default check is tested on its own.
 */
class DlnaClientTest {
    private val loopback: (HttpUrl) -> Boolean = { it.scheme == "http" && it.host == "127.0.0.1" }
    private val closers = mutableListOf<AutoCloseable>()

    @After
    fun close() = closers.forEach { it.close() }

    private fun description(control: String = "/ctl") = """<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device>
<deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType><friendlyName>Fake NAS</friendlyName><manufacturer>Example</manufacturer>
<UDN>uuid:fake-1</UDN><serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
<controlURL>$control</controlURL></service></serviceList></device></root>"""

    private fun browseAnswer(start: Int) =
        """<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:BrowseResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1">""" +
            "<Result>&lt;DIDL-Lite xmlns=\"urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\" xmlns:upnp=\"urn:schemas-upnp-org:metadata-1-0/upnp/\"&gt;" +
            "&lt;item id=\"i$start\"&gt;&lt;dc:title&gt;Clip $start&lt;/dc:title&gt;&lt;upnp:class&gt;object.item.videoItem&lt;/upnp:class&gt;" +
            "&lt;res protocolInfo=\"http-get:*:video/mp4:*\"&gt;/media/$start.mp4&lt;/res&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;</Result>" +
            "<NumberReturned>1</NumberReturned><TotalMatches>2</TotalMatches></u:BrowseResponse></s:Body></s:Envelope>"

    private fun server(handler: (Seen) -> Answer) = FakeHttp(handler).also { closers += it }

    private fun nas() = server { req ->
        when (req.path) {
            "/desc.xml" -> Answer(200, description())
            "/ctl" -> Answer(200, browseAnswer(Regex("<StartingIndex>(\\d+)").find(req.body)!!.groupValues[1].toInt()))
            else -> Answer(404, "")
        }
    }

    private fun ssdpFor(http: FakeHttp, server: String = "Linux/5 UPnP/1.0 ExampleDLNA/1.3") = FakeSsdp { msg ->
        if (!msg.startsWith("M-SEARCH")) null else "HTTP/1.1 200 OK\r\nLOCATION: ${http.url("/desc.xml")}\r\nSERVER: $server\r\nST: urn:schemas-upnp-org:device:MediaServer:1\r\nUSN: uuid:fake-1\r\n\r\n"
    }.also { closers += it }

    @Test
    fun findsBrowsesAndPagesAFakeServer() = runBlocking {
        val http = nas()
        val ssdp = ssdpFor(http)
        val found = SsdpSearcher(InetSocketAddress("127.0.0.1", ssdp.port), windowMs = 600, repeats = 2, allow = loopback).search()
        assertEquals(listOf(http.url("/desc.xml")), found.map { it.first.toString() })
        // Two searches sent (the repeats), one device kept.
        assertEquals(2, ssdp.received.size)
        assertTrue(ssdp.received.all { it.contains("ST: urn:schemas-upnp-org:device:MediaServer:1") })

        val client = DlnaClient(allow = loopback)
        val device = client.describe(found.single().first)!!
        assertEquals("Fake NAS", device.friendlyName)
        val pager = BrowsePager({ start, count -> client.browse(device, ContentDirectory.ROOT, start, count) })
        while (pager.loadMore()) { }
        assertEquals(listOf("i0", "i1"), pager.entries.map { it.id })
        assertEquals(http.url("/media/1.mp4"), (pager.entries[1] as DlnaEntry.Media).url)

        val browse = http.seen.filter { it.path == "/ctl" }
        assertEquals(2, browse.size)
        assertEquals("POST", browse[0].method)
        assertEquals("\"urn:schemas-upnp-org:service:ContentDirectory:1#Browse\"", browse[0].headers["soapaction"])
        assertTrue(browse[0].headers["content-type"]!!.startsWith("text/xml"))
        assertTrue(browse[1].body.contains("<StartingIndex>1</StartingIndex>"))
    }

    @Test
    fun noVcrxSignInOrHeaderEverReachesTheDevice() = runBlocking {
        val http = nas()
        val client = DlnaClient(allow = loopback)
        val device = client.describe(http.url("/desc.xml").toHttpUrl())!!
        client.browse(device, "0", 0)
        // And the picture client, which wraps the same one.
        DlnaClient.imageClient(DlnaClient.httpClient()).newCall(Request.Builder().url(http.url("/desc.xml")).build()).execute().close()
        assertEquals(3, http.seen.size)
        for (req in http.seen) {
            assertNull(req.headers["authorization"])
            assertNull(req.headers["cookie"])
            assertEquals(DlnaClient.USER_AGENT, req.headers["user-agent"])
            for ((k, v) in req.headers) {
                assertFalse("$k: $v", k.contains("vcrx", ignoreCase = true) || v.contains("vcrx", ignoreCase = true))
            }
        }
    }

    @Test
    fun redirectsAreNotFollowed() = runBlocking {
        val http = server { req -> if (req.path == "/desc.xml") Answer(302, "", mapOf("Location" to "/elsewhere.xml")) else Answer(200, description()) }
        try {
            DlnaClient(allow = loopback).describe(http.url("/desc.xml").toHttpUrl())
            fail("a redirect was followed")
        } catch (e: DlnaException) {
            assertEquals("The device answered 302.", e.message)
        }
        assertEquals(listOf("/desc.xml"), http.seen.map { it.path })
    }

    @Test
    fun aBodyOverTheLimitIsRefusedWhateverItsLengthSays() = runBlocking {
        val big = ByteArray((DlnaClient.MAX_DESCRIPTION + 1).toInt()) { 'a'.code.toByte() }
        for (noLength in listOf(false, true)) {
            val http = server { Answer(200, big, noLength = noLength) }
            try {
                DlnaClient(allow = loopback).describe(http.url("/desc.xml").toHttpUrl())
                fail("an oversized description was read")
            } catch (e: DlnaException) {
                assertEquals("The device sent more than this app reads.", e.message)
            }
        }
        val pictures = server { Answer(200, ByteArray((DlnaClient.MAX_IMAGE + 1).toInt()), noLength = true) }
        try {
            DlnaClient.imageClient(DlnaClient.httpClient()).newCall(Request.Builder().url(pictures.url("/big.jpg")).build()).execute().close()
            fail("an oversized picture was read")
        } catch (_: IOException) {
        }
    }

    @Test
    fun aDeviceThatNeverAnswersTimesOut() = runBlocking {
        val http = server { Answer(stall = true) }
        val started = System.currentTimeMillis()
        try {
            DlnaClient(allow = loopback, callTimeoutS = 1).describe(http.url("/desc.xml").toHttpUrl())
            fail("no timeout")
        } catch (e: DlnaException) {
            assertEquals("The device did not answer.", e.message)
        }
        assertTrue(System.currentTimeMillis() - started < 5_000)
    }

    @Test
    fun theDefaultCheckRefusesBeforeAnyRequest() = runBlocking {
        val http = nas()
        try {
            DlnaClient().describe(http.url("/desc.xml").toHttpUrl())
            fail("loopback was asked")
        } catch (e: DlnaException) {
            assertEquals("Not a home network address.", e.message)
        }
        val device = DlnaDevice("uuid:x", "X", location = http.url("/desc.xml"), controlUrl = http.url("/ctl"))
        try {
            DlnaClient().browse(device, "0", 0)
            fail("loopback was asked")
        } catch (e: DlnaException) {
            assertEquals("Not a home network address.", e.message)
        }
        assertTrue(http.seen.isEmpty())
        // The search drops a LAN-looking answer from a sender that is not the LOCATION's host.
        val liar = FakeSsdp { "HTTP/1.1 200 OK\r\nLOCATION: http://192.168.1.20:8200/desc.xml\r\n\r\n" }.also { closers += it }
        assertTrue(SsdpSearcher(InetSocketAddress("127.0.0.1", liar.port), windowMs = 400, repeats = 1).search().isEmpty())
    }

    @Test
    fun vcrxItselfIsLeftOutOnlyWhenItIsTheSignedInServer() = runBlocking {
        val http = nas()
        val vcrxSsdp = ssdpFor(http, server = "linux/1.0 UPnP/1.0 VCRX/0.9.0")
        val search = { SsdpSearcher(InetSocketAddress("127.0.0.1", vcrxSsdp.port), windowMs = 500, repeats = 1, allow = loopback) }
        val signedInHere = DlnaHome({ "http://127.0.0.1:3750" }, DlnaClient(allow = loopback), search)
        signedInHere.refresh()
        assertEquals(DlnaSearchState.Found(emptyList()), signedInHere.search.value)
        // Another VCRX (another host) still shows.
        val elsewhere = DlnaHome({ "http://192.168.1.99:3750" }, DlnaClient(allow = loopback), search)
        elsewhere.refresh()
        assertEquals(listOf("Fake NAS"), (elsewhere.search.value as DlnaSearchState.Found).servers.map { it.friendlyName })
        assertEquals("Fake NAS", elsewhere.server("uuid:fake-1")?.friendlyName)
    }

    @Test
    fun aSearchCutShortGoesBackToIdle() = runBlocking {
        val quiet = FakeSsdp { null }.also { closers += it }
        val home = DlnaHome({ null }, DlnaClient(allow = loopback), { SsdpSearcher(InetSocketAddress("127.0.0.1", quiet.port), windowMs = 3_000, repeats = 1, allow = loopback) })
        val job = launch(Dispatchers.Default) { home.refresh() }
        while (home.search.value != DlnaSearchState.Searching) yield()
        job.cancelAndJoin()
        assertEquals(DlnaSearchState.Idle, home.search.value)
    }

    @Test
    fun selfDetectionRules() {
        val d = DlnaDevice("uuid:v", "VCRX", manufacturer = "VCRX", location = "http://192.168.1.20:3751/dlna/device.xml", controlUrl = "http://192.168.1.20:3751/dlna/control/cds")
        val r = SsdpReply(d.location, server = "linux/1.0 UPnP/1.0 VCRX/0.9.0")
        assertTrue(DlnaHome.isVcrxItself(d, r, setOf("192.168.1.20")))
        assertTrue(DlnaHome.isVcrxItself(d, r.copy(server = "x"), setOf("192.168.1.20")))
        assertTrue(DlnaHome.isVcrxItself(d.copy(manufacturer = "Other"), r, setOf("192.168.1.20")))
        // Same host, but a different media server on it (a NAS running both).
        assertFalse(DlnaHome.isVcrxItself(d.copy(manufacturer = "Other"), r.copy(server = "Linux UPnP/1.0 MiniDLNA/1.3"), setOf("192.168.1.20")))
        // A VCRX on another host.
        assertFalse(DlnaHome.isVcrxItself(d, r, setOf("192.168.1.21")))
        assertFalse(DlnaHome.isVcrxItself(d, r, emptySet()))
        assertEquals(setOf("192.168.1.20"), DlnaHome.selfAddresses("http://192.168.1.20:3750"))
        assertEquals(emptySet<String>(), DlnaHome.selfAddresses(null))
    }
}
