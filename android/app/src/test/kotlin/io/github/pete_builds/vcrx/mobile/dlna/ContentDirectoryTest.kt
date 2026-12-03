package io.github.pete_builds.vcrx.mobile.dlna

import kotlinx.coroutines.runBlocking
import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class ContentDirectoryTest {
    private val base = "http://192.168.1.20:8200/ctl/ContentDir".toHttpUrl()

    private fun escape(s: String) = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")

    private fun didl(body: String) =
        """<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" """ +
            """xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/">$body</DIDL-Lite>"""

    private fun response(didl: String, returned: String = "3", total: String = "3") =
        """<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">""" +
            """<s:Body><u:BrowseResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><Result>${escape(didl)}</Result>""" +
            "<NumberReturned>$returned</NumberReturned><TotalMatches>$total</TotalMatches><UpdateID>1</UpdateID></u:BrowseResponse></s:Body></s:Envelope>"

    private val folder = """<container id="64$1" parentID="64" restricted="1" childCount="12"><dc:title>Films &amp; Shows</dc:title><upnp:class>object.container.storageFolder</upnp:class></container>"""
    private val film = """<item id="64$1$2" parentID="64$1" restricted="1"><dc:title>Night Train</dc:title><upnp:class>object.item.videoItem</upnp:class>""" +
        """<upnp:albumArtURI dlna:profileID="JPEG_TN">/Thumbnails/2.jpg</upnp:albumArtURI>""" +
        """<res protocolInfo="http-get:*:video/x-matroska:DLNA.ORG_OP=01;DLNA.ORG_CI=0" duration="1:42:07.250" size="1234">http://192.168.1.20:8200/MediaItems/2.mkv</res>""" +
        """<res protocolInfo="http-get:*:image/jpeg:*">http://192.168.1.20:8200/Thumbnails/2.jpg</res></item>"""
    private val song = """<item id="a1" parentID="64"><dc:title>Track One</dc:title><upnp:class>object.item.audioItem.musicTrack</upnp:class>""" +
        """<upnp:artist>The Example Band</upnp:artist><upnp:album>Live</upnp:album>""" +
        """<res protocolInfo="http-get:*:audio/mpeg:DLNA.ORG_OP=10" duration="0:03:05">MediaItems/a1.mp3</res></item>"""

    @Test
    fun theBrowseRequestIsEscapedSoap() {
        val body = ContentDirectory.browseBody("urn:schemas-upnp-org:service:ContentDirectory:1", "a<b>&\"c'", 100, 50)
        assertTrue(body.contains("<ObjectID>a&lt;b&gt;&amp;&quot;c&apos;</ObjectID>"))
        assertTrue(body.contains("<BrowseFlag>BrowseDirectChildren</BrowseFlag>"))
        assertTrue(body.contains("<StartingIndex>100</StartingIndex><RequestedCount>50</RequestedCount>"))
        assertTrue(body.contains("""<u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1">"""))
        assertEquals("\"urn:schemas-upnp-org:service:ContentDirectory:1#Browse\"", ContentDirectory.soapAction("urn:schemas-upnp-org:service:ContentDirectory:1"))
        // It parses as the XML it claims to be, round trip.
        assertEquals("Envelope", SafeXml.parse(body).local)
    }

    @Test
    fun foldersAndItemsAreRead() {
        val page = ContentDirectory.parseResponse(response(didl(folder + film + song)), base)
        assertEquals(3, page.returned)
        assertEquals(3, page.total)
        val f = page.entries[0] as DlnaEntry.Folder
        assertEquals("64$1", f.id)
        assertEquals("Films & Shows", f.title)
        assertEquals(12, f.childCount)
        val v = page.entries[1] as DlnaEntry.Media
        assertEquals(DlnaKind.Video, v.kind)
        assertEquals("http://192.168.1.20:8200/MediaItems/2.mkv", v.url)
        assertEquals("video/x-matroska", v.mimeType)
        assertEquals(((1 * 60 + 42) * 60 + 7) * 1000L + 250, v.durationMs)
        assertEquals("http://192.168.1.20:8200/Thumbnails/2.jpg", v.artUrl)
        assertTrue(v.seekable)
        assertTrue(v.playable)
        val a = page.entries[2] as DlnaEntry.Media
        assertEquals(DlnaKind.Audio, a.kind)
        // A relative res resolves against the control URL's directory.
        assertEquals("http://192.168.1.20:8200/ctl/MediaItems/a1.mp3", a.url)
        assertEquals("The Example Band", a.artist)
        assertEquals("Live", a.album)
        assertEquals(185_000L, a.durationMs)
        // DLNA.ORG_OP=10: time seek only, no byte ranges.
        assertFalse(a.seekable)
    }

    @Test
    fun vcrxsOwnDidlIsRead() {
        // The shape server/internal/dlna/browse.go writes for a track.
        val item = """<item id="t42" parentID="a7" restricted="1"><dc:title>Song</dc:title><upnp:class>object.item.audioItem.musicTrack</upnp:class>""" +
            """<res protocolInfo="http-get:*:audio/flac:DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000" size="31234567" duration="0:04:01.000">""" +
            "http://192.168.1.20:3751/dlna/media/t42.flac</res></item>"
        val m = ContentDirectory.parseResponse(response(didl(item), "1", "1"), "http://192.168.1.20:3751/dlna/control/cds".toHttpUrl()).entries.single() as DlnaEntry.Media
        assertEquals("http://192.168.1.20:3751/dlna/media/t42.flac", m.url)
        assertEquals("audio/flac", m.mimeType)
        assertEquals(241_000L, m.durationMs)
        assertTrue(m.seekable)
    }

    @Test
    fun addressesOffTheLanAreDropped() {
        val sneaky = """<item id="x"><dc:title>X</dc:title><upnp:class>object.item.videoItem</upnp:class>""" +
            """<upnp:albumArtURI>http://8.8.8.8/a.jpg</upnp:albumArtURI>""" +
            """<res protocolInfo="http-get:*:video/mp4:*">http://8.8.8.8/x.mp4</res>""" +
            """<res protocolInfo="http-get:*:video/mp4:*">http://127.0.0.1:3750/api/v1/me</res>""" +
            """<res protocolInfo="http-get:*:video/mp4:*">file:///sdcard/x.mp4</res>""" +
            """<res protocolInfo="http-get:*:video/mp4:*">https://192.168.1.20/x.mp4</res>""" +
            """<res protocolInfo="rtsp-rtp-udp:*:video/mp4:*">http://192.168.1.20/rtsp.mp4</res>""" +
            """<res protocolInfo="http-get:*:video/mp4:*">http://nas.local/x.mp4</res></item>"""
        val m = ContentDirectory.parseResponse(response(didl(sneaky), "1", "1"), base).entries.single() as DlnaEntry.Media
        assertNull(m.url)
        assertNull(m.artUrl)
        assertFalse(m.playable)
        // Another LAN address is fine: a server may keep its files on a second box.
        val other = sneaky.replace("http://nas.local/x.mp4", "http://192.168.1.30/x.mp4")
        assertEquals("http://192.168.1.30/x.mp4", (ContentDirectory.parseResponse(response(didl(other), "1", "1"), base).entries.single() as DlnaEntry.Media).url)
    }

    @Test
    fun malformedNumbersAndMissingPartsDoNotFail() {
        val odd = """<container id="c"><upnp:class>object.container</upnp:class></container>""" +
            """<container><dc:title>no id</dc:title></container>""" +
            """<item id="i" ><dc:title>  </dc:title><res duration="99:99:99" protocolInfo="garbage">http://192.168.1.20/i</res></item>""" +
            """<container id="c2" childCount="-4"><dc:title>c2</dc:title></container>"""
        val page = ContentDirectory.parseResponse(response(didl(odd), "lots", "-7"), base)
        // Four rows read (paging counts them all), three with an id.
        assertEquals(4, page.returned)
        assertEquals(0, page.total)
        assertEquals(listOf("c", "i", "c2"), page.entries.map { it.id })
        assertEquals("Untitled", page.entries[0].title)
        assertEquals("Untitled", page.entries[1].title)
        val i = page.entries[1] as DlnaEntry.Media
        assertNull(i.durationMs)
        assertEquals(DlnaKind.Other, i.kind)
        assertFalse(i.playable)
        assertNull((page.entries[2] as DlnaEntry.Folder).childCount)
        // A number too large for an Int is capped, not an exception.
        assertEquals(Int.MAX_VALUE, ContentDirectory.parseResponse(response(didl(""), "0", "99999999999999"), base).total)
    }

    @Test
    fun playlistsAreNeverOffered() {
        // HLS or DASH would hand the player further addresses, so such a res is dropped.
        val hls = """<item id="h"><dc:title>H</dc:title><upnp:class>object.item.videoItem</upnp:class>""" +
            """<res protocolInfo="http-get:*:application/vnd.apple.mpegurl:*">http://192.168.1.20/live/stream</res>""" +
            """<res protocolInfo="http-get:*:video/mp2t:*">http://192.168.1.20/media/film.m3u8</res>""" +
            """<res protocolInfo="http-get:*:application/dash+xml:*">http://192.168.1.20/media/film.mpd</res></item>"""
        val m = ContentDirectory.parseResponse(response(didl(hls), "1", "1"), base).entries.single() as DlnaEntry.Media
        assertNull(m.url)
        assertFalse(m.playable)
        // The same item with a plain file too plays that file.
        val withFile = hls.replace("</item>", """<res protocolInfo="http-get:*:video/mp4:*">http://192.168.1.20/media/film.mp4</res></item>""")
        assertEquals("http://192.168.1.20/media/film.mp4", (ContentDirectory.parseResponse(response(didl(withFile), "1", "1"), base).entries.single() as DlnaEntry.Media).url)
    }

    @Test
    fun rowKeysCannotClashWithTheListsOwnItems() {
        assertEquals("o:more", DlnaEntry.Folder("more", "More").key)
        assertFalse(DlnaEntry.Media("more", "x", DlnaKind.Audio, null).key == "more")
    }

    @Test
    fun durations() {
        assertEquals(0L, Didl.durationMs("0:00:00"))
        assertEquals(3_723_400L, Didl.durationMs("1:02:03.4"))
        assertEquals(3_723_045L, Didl.durationMs("1:02:03.045"))
        assertEquals(3_723_500L, Didl.durationMs("1:02:03.1/2"))
        assertEquals(360_000_000L, Didl.durationMs("100:00:00"))
        for (bad in listOf("", "1:2", "1:60:00", "1:00:60", "-1:00:00", "a:b:c", "1:02:03.1/0", "1:02:03.3/2", "1234567:00:00", "1:02:03.", "1:02:03.0000000001")) {
            assertNull(bad, Didl.durationMs(bad))
        }
    }

    @Test
    fun protocolInfo() {
        assertEquals(ProtocolInfo("http-get", "video/mp4", true), ProtocolInfo.parse("http-get:*:video/mp4:DLNA.ORG_PN=AVC;DLNA.ORG_OP=01"))
        assertEquals(ProtocolInfo("http-get", "audio/mpeg", false), ProtocolInfo.parse("http-get:*:audio/mpeg:DLNA.ORG_OP=10"))
        assertEquals(ProtocolInfo("http-get", "audio/mpeg", null), ProtocolInfo.parse("http-get:*:audio/mpeg:*"))
        assertEquals(ProtocolInfo("http-get", "audio/mpeg", null), ProtocolInfo.parse("http-get:*:audio/mpeg:DLNA.ORG_OP=zz"))
        assertNull(ProtocolInfo.parse("http-get"))
    }

    @Test
    fun aFaultCarriesTheDevicesReasonTrimmed() {
        val fault = """<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring>""" +
            """<detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>701</errorCode><errorDescription>No such object""" + "x".repeat(300) +
            "</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>"
        try {
            ContentDirectory.parseResponse(fault, base)
            fail("a fault parsed")
        } catch (e: DlnaException) {
            assertTrue(e.message!!.startsWith("The server could not open this folder: No such object"))
            assertTrue(e.message!!.length < 200)
        }
    }

    @Test
    fun hostileXmlIsRefused() {
        val billion = """<?xml version="1.0"?><!DOCTYPE lolz [<!ENTITY lol "lol"><!ENTITY lol2 "&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;">]><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>&lol2;</s:Body></s:Envelope>"""
        val external = """<?xml version="1.0"?><!doctype x SYSTEM "http://192.168.1.20/evil.dtd"><x/>"""
        val inResult = response(didl("") + "") .replace("&lt;DIDL-Lite", "&lt;!DOCTYPE d [&lt;!ENTITY e SYSTEM \"file:///etc/hosts\"&gt;]&gt;&lt;DIDL-Lite")
        for (xml in listOf(billion, external, inResult, "<a><!ENTITY x \"y\"></a>", "<a><!ELEMENT a ANY></a>")) {
            try {
                ContentDirectory.parseResponse(xml, base)
                fail("parsed: $xml")
            } catch (e: DlnaException) {
                // The app's own check refuses it, not only the JVM's parser (whose switches Android lacks).
                assertEquals("The device sent XML with a document type declaration, which is not allowed.", e.message)
            }
        }
        // Comments and CDATA are not declarations.
        val withCdata = response(didl("<!-- note --><item id=\"q\"><dc:title><![CDATA[A <b> & c]]></dc:title></item>"), "1", "1")
        assertEquals("A <b> & c", ContentDirectory.parseResponse(withCdata, base).entries.single().title)
    }

    @Test
    fun notABrowseResponseOrNotDidlIsAnError() {
        for (xml in listOf("<x/>", """<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Other/></s:Body></s:Envelope>""", "not xml at all", "")) {
            try {
                ContentDirectory.parseResponse(xml, base)
                fail("parsed: $xml")
            } catch (_: DlnaException) {
            }
        }
        try {
            ContentDirectory.parseResponse(response("<NotDidl/>"), base)
            fail("not DIDL parsed")
        } catch (_: DlnaException) {
        }
    }

    @Test
    fun aHugeListingIsReadOnlyUpToTheLimit() {
        val many = (1..ContentDirectory.MAX_ENTRIES_PER_PAGE + 50).joinToString("") { """<container id="c$it"><dc:title>$it</dc:title></container>""" }
        val page = ContentDirectory.parseResponse(response(didl(many)), base)
        assertEquals(ContentDirectory.MAX_ENTRIES_PER_PAGE, page.entries.size)
        assertEquals(ContentDirectory.MAX_ENTRIES_PER_PAGE, page.returned)
    }

    @Test
    fun pagingStopsWhereItShould() {
        // Total known: up to it.
        assertEquals(100, BrowsePaging.next(0, 100, BrowsePage(emptyList(), 100, 250)))
        assertEquals(200, BrowsePaging.next(100, 100, BrowsePage(emptyList(), 100, 250)))
        assertNull(BrowsePaging.next(200, 100, BrowsePage(emptyList(), 50, 250)))
        // A server that sends fewer than asked but says there are more is followed.
        assertEquals(40, BrowsePaging.next(0, 100, BrowsePage(emptyList(), 40, 250)))
        // Total unknown (0): a short page is the last one.
        assertEquals(100, BrowsePaging.next(0, 100, BrowsePage(emptyList(), 100, 0)))
        assertNull(BrowsePaging.next(100, 100, BrowsePage(emptyList(), 99, 0)))
        // Nothing sent: done, whatever the total says.
        assertNull(BrowsePaging.next(0, 100, BrowsePage(emptyList(), 0, 1_000_000)))
        // A server claiming millions stops at the cap.
        assertNull(BrowsePaging.next(BrowsePaging.MAX_ENTRIES - 100, 100, BrowsePage(emptyList(), 100, 1_000_000)))
    }

    @Test
    fun thePagerFollowsPagesAndDropsRepeats() = runBlocking {
        val asked = mutableListOf<Pair<Int, Int>>()
        // The server's listing names f0 twice.
        val listing = listOf("f0", "f1", "f0", "f2", "f3").mapIndexed { i, id -> DlnaEntry.Folder(id, "F$i") }
        val pager = BrowsePager({ start, count ->
            asked += start to count
            val rows = listing.drop(start).take(count)
            BrowsePage(rows, rows.size, listing.size)
        }, pageSize = 2)
        while (pager.loadMore()) { }
        assertEquals(listOf("f0", "f1", "f2", "f3"), pager.entries.map { it.id })
        // The first f0 is kept.
        assertEquals("F0", pager.entries[0].title)
        assertTrue(pager.complete)
        assertEquals(listOf(0 to 2, 2 to 2, 4 to 2), asked)
        assertFalse(pager.loadMore())
    }

    @Test
    fun pagesThatAddNothingAreSkippedNotWaitedOn() = runBlocking {
        // The same two rows on every page, total unknown: a few repeats end the folder.
        var calls = 0
        val pager = BrowsePager({ _, count ->
            calls++
            BrowsePage(listOf(DlnaEntry.Folder("a", "A"), DlnaEntry.Folder("b", "B")), count, 0)
        }, pageSize = 2)
        assertTrue(pager.loadMore())
        assertEquals(1, calls)
        assertTrue(pager.loadMore())
        assertTrue(pager.complete)
        assertEquals(listOf("a", "b"), pager.entries.map { it.id })
        assertEquals(1 + BrowsePager.MAX_EMPTY_PAGES, calls)
        assertFalse(pager.loadMore())
    }

    @Test
    fun aServerThatNeverStopsIsCut() = runBlocking {
        var calls = 0
        val pager = BrowsePager({ start, count ->
            calls++
            BrowsePage((start until start + count).map { DlnaEntry.Folder("f$it", "F") }, count, 0)
        })
        while (pager.loadMore()) { }
        assertEquals(BrowsePaging.MAX_ENTRIES / BrowsePaging.PAGE_SIZE, calls)
        assertEquals(BrowsePaging.MAX_ENTRIES, pager.entries.size)
    }
}
