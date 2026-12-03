package io.github.pete_builds.vcrx.mobile.dlna

import java.net.InetSocketAddress
import kotlinx.coroutines.runBlocking
import okhttp3.Request
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test

/**
 * The client against a real VCRX DLNA server (scripts/dev-server.sh with
 * DLNA on), when VCRX_DLNA_INTEROP names its SSDP address as host:port.
 * Skipped otherwise, so CI never depends on a server. The search is unicast
 * to that address, which SSDP answers like a multicast one.
 */
class DlnaInteropTest {
    @Test
    fun browsesAndOpensAFileOnARealVcrxServer() = runBlocking {
        val target = System.getenv("VCRX_DLNA_INTEROP")
        assumeTrue("VCRX_DLNA_INTEROP is not set", !target.isNullOrBlank())
        val (host, port) = target!!.split(':').let { it[0] to it[1].toInt() }
        val found = SsdpSearcher(InetSocketAddress(host, port), windowMs = 2_000, repeats = 2).search()
        println("interop: ${found.size} answer(s): ${found.map { it.first }}")
        assertTrue("no answer from $target", found.isNotEmpty())
        val client = DlnaClient()
        val device = client.describe(found.first().first)!!
        println("interop: ${device.friendlyName} / ${device.manufacturer} / ${device.controlUrl}")
        assertEquals("VCRX", device.manufacturer)
        // Signed in to this VCRX: it is left out of Home network. Signed in elsewhere: it shows.
        val search = { SsdpSearcher(InetSocketAddress(host, port), windowMs = 2_000, repeats = 2) }
        val here = DlnaHome({ "http://$host:3750" }, client, search).also { it.refresh() }.search.value
        val elsewhere = DlnaHome({ "http://192.168.1.250:3750" }, client, search).also { it.refresh() }.search.value
        println("interop: signed in here -> $here; elsewhere -> ${(elsewhere as? DlnaSearchState.Found)?.servers?.map { it.friendlyName }}")
        assertEquals(DlnaSearchState.Found(emptyList()), here)
        assertEquals(listOf(device.udn), (elsewhere as DlnaSearchState.Found).servers.map { it.udn })
        // Depth first until a playable video and a playable song turn up.
        val found2 = HashMap<DlnaKind, DlnaEntry.Media>()
        val queue = ArrayDeque(listOf(ContentDirectory.ROOT))
        var folders = 0
        var biggest: Pair<String, List<String>>? = null
        while (found2.size < 2 && queue.isNotEmpty() && folders < 60) {
            val id = queue.removeFirst()
            folders++
            val pager = BrowsePager({ s, c -> client.browse(device, id, s, c) })
            while (pager.loadMore()) { }
            println("interop: folder $id: ${pager.entries.size} rows: ${pager.entries.take(4).map { it.title }}")
            if (pager.entries.size > (biggest?.second?.size ?: 0)) biggest = id to pager.entries.map { it.id }
            pager.entries.filterIsInstance<DlnaEntry.Media>().filter { it.playable }.forEach { found2.putIfAbsent(it.kind, it) }
            queue.addAll(0, pager.entries.filterIsInstance<DlnaEntry.Folder>().map { it.id })
        }
        assertEquals("a video and a song in $folders folders", setOf(DlnaKind.Video, DlnaKind.Audio), found2.keys)
        // Paging: the biggest folder seen, four rows at a time, comes out the same as in one page.
        val big = biggest ?: error("no folder")
        val small = BrowsePager({ s, c -> client.browse(device, big.first, s, c) }, pageSize = 4)
        var pages = 0
        while (small.loadMore()) pages++
        println("interop: folder ${big.first} in pages of 4: $pages pages, ${small.entries.size} rows")
        assertEquals(big.second, small.entries.map { it.id })
        assertTrue(pages > 1)
        for (m in found2.values) {
            println("interop: playable ${m.kind} ${m.title} ${m.mimeType} ${m.durationMs}ms seekable=${m.seekable} ${m.url}")
            // The player's request: a byte range through the DLNA client, after the same check the player makes.
            val target2 = DlnaUri.target(DlnaUri.wrap(m.url!!)!!)!!
            DlnaClient.httpClient().newCall(Request.Builder().url(target2).header("Range", "bytes=0-1023").build()).execute().use { r ->
                println("interop: GET range -> ${r.code} ${r.header("Content-Type")} ${r.header("Content-Range")}")
                assertEquals(206, r.code)
                assertEquals(1024, r.body.bytes().size)
            }
        }
    }
}
