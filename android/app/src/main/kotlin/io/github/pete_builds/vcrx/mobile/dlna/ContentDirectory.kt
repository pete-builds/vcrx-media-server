package io.github.pete_builds.vcrx.mobile.dlna

import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import org.w3c.dom.Element

/** What a DLNA item is, for the icon on its row and which player opens it. */
enum class DlnaKind { Video, Audio, Image, Other }

/** One row of a folder on a media server: a folder or a file. */
sealed interface DlnaEntry {
    val id: String
    val title: String

    /** The row's key in a list: prefixed, so no object id can clash with a list's own items ("more"). */
    val key: String get() = "o:$id"

    data class Folder(override val id: String, override val title: String, val childCount: Int? = null) : DlnaEntry

    data class Media(
        override val id: String,
        override val title: String,
        val kind: DlnaKind,
        /** The file's address (a res), on a LAN address; null when the item has none the app can use. */
        val url: String?,
        val mimeType: String? = null,
        val durationMs: Long? = null,
        val artist: String = "",
        val album: String = "",
        val artUrl: String? = null,
        /** False only when the server says it cannot answer byte ranges (DLNA.ORG_OP). */
        val seekable: Boolean = true,
    ) : DlnaEntry {
        /** Whether a press plays it: video or audio with an address. */
        val playable: Boolean get() = url != null && (kind == DlnaKind.Video || kind == DlnaKind.Audio)
    }
}

/** One page of a Browse: its rows, how many the server sent, and how many there are in all (0 when it does not say). */
data class BrowsePage(val entries: List<DlnaEntry>, val returned: Int, val total: Int)

/** ContentDirectory Browse: the SOAP request, the response, and the DIDL-Lite inside it. */
object ContentDirectory {
    const val ROOT = "0"

    /** No more than this many rows are read from one response. */
    const val MAX_ENTRIES_PER_PAGE = 2_000

    /** The SOAPACTION header for Browse on [serviceType], quoted as UPnP requires. */
    fun soapAction(serviceType: String) = "\"$serviceType#Browse\""

    /** The Browse request: [objectId]'s children from [start], at most [count]. */
    fun browseBody(serviceType: String, objectId: String, start: Int, count: Int): String =
        """<?xml version="1.0" encoding="utf-8"?>""" +
            """<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">""" +
            """<s:Body><u:Browse xmlns:u="${esc(serviceType)}">""" +
            "<ObjectID>${esc(objectId)}</ObjectID>" +
            "<BrowseFlag>BrowseDirectChildren</BrowseFlag>" +
            "<Filter>*</Filter>" +
            "<StartingIndex>${start.coerceAtLeast(0)}</StartingIndex>" +
            "<RequestedCount>${count.coerceAtLeast(0)}</RequestedCount>" +
            "<SortCriteria></SortCriteria>" +
            "</u:Browse></s:Body></s:Envelope>"

    /**
     * Reads a Browse response: a SOAP fault becomes a [DlnaException] with the
     * device's own words (trimmed), and the Result is parsed as DIDL-Lite.
     * [returned] is the number of rows in the result before any is dropped,
     * so paging moves past rows the app will not show.
     */
    fun parseResponse(xml: String, base: HttpUrl, allow: (HttpUrl) -> Boolean = LanHosts::allowed): BrowsePage {
        val envelope = SafeXml.parse(xml)
        val body = envelope.child("Body") ?: throw DlnaException("The device sent a reply that is not a Browse result.")
        body.child("Fault")?.let { fault ->
            val upnp = fault.child("detail")?.child("UPnPError")
            val why = shown(upnp?.text("errorDescription"), 120) ?: shown(fault.text("faultstring"), 120) ?: "an error"
            throw DlnaException("The server could not open this folder: $why.")
        }
        val response = body.elements().firstOrNull { it.local == "BrowseResponse" }
            ?: throw DlnaException("The device sent a reply that is not a Browse result.")
        val result = response.child("Result")?.textContent.orEmpty()
        val total = response.text("TotalMatches")?.toLongOrNull()?.coerceIn(0, Int.MAX_VALUE.toLong())?.toInt() ?: 0
        val (entries, raw) = if (result.isBlank()) emptyList<DlnaEntry>() to 0 else Didl.parse(result, base, allow)
        return BrowsePage(entries, raw, total)
    }

    private fun esc(s: String) = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("\"", "&quot;").replace("'", "&apos;")
}

/** DIDL-Lite: the containers and items a Browse returns. */
object Didl {
    /**
     * The rows of [didl] and the count of container and item elements read
     * (at most [ContentDirectory.MAX_ENTRIES_PER_PAGE]). Relative addresses
     * resolve against [base]; an address that is not on the LAN is dropped,
     * and an item whose every res is dropped has no [DlnaEntry.Media.url].
     */
    fun parse(didl: String, base: HttpUrl, allow: (HttpUrl) -> Boolean = LanHosts::allowed): Pair<List<DlnaEntry>, Int> {
        val root = SafeXml.parse(didl)
        if (root.local != "DIDL-Lite") throw DlnaException("The device sent a folder listing this app cannot read.")
        val out = ArrayList<DlnaEntry>()
        var raw = 0
        for (e in root.elements()) {
            if (e.local != "container" && e.local != "item") continue
            if (raw >= ContentDirectory.MAX_ENTRIES_PER_PAGE) break
            raw++
            val id = e.attr("id")?.take(1024) ?: continue
            val title = shown(e.text("title")) ?: "Untitled"
            if (e.local == "container") {
                out += DlnaEntry.Folder(id, title, e.attr("childCount")?.toIntOrNull()?.takeIf { it >= 0 })
            } else {
                out += item(e, id, title, base, allow)
            }
        }
        return out to raw
    }

    private fun item(e: Element, id: String, title: String, base: HttpUrl, allow: (HttpUrl) -> Boolean): DlnaEntry.Media {
        val cls = e.text("class").orEmpty()
        val classKind = when {
            cls.startsWith("object.item.videoItem") -> DlnaKind.Video
            cls.startsWith("object.item.audioItem") -> DlnaKind.Audio
            cls.startsWith("object.item.imageItem") -> DlnaKind.Image
            else -> null
        }
        data class Res(val url: HttpUrl, val info: ProtocolInfo?, val durationMs: Long?)
        val resources = e.children("res").mapNotNull { r ->
            val info = r.attr("protocolInfo")?.let(ProtocolInfo::parse)
            if (info != null && info.protocol != "http-get") return@mapNotNull null
            val url = resolve(r.textContent?.trim().orEmpty(), base, allow) ?: return@mapNotNull null
            // A playlist (HLS, DASH) would hand the player more addresses: never offered.
            if (DlnaUri.isManifest(url.toString(), info?.mime)) return@mapNotNull null
            Res(url, info, r.attr("duration")?.let(::durationMs))
        }
        val kind = classKind ?: kindOfMime(resources.firstOrNull()?.info?.mime)
        // The first res of the item's own kind, as servers list the original first; else the first at all.
        val chosen = resources.firstOrNull { kindOfMime(it.info?.mime) == kind } ?: resources.firstOrNull()
        val art = e.children("albumArtURI").firstNotNullOfOrNull { resolve(it.textContent?.trim().orEmpty(), base, allow) }
        return DlnaEntry.Media(
            id = id,
            title = title,
            kind = kind,
            url = chosen?.url?.toString(),
            mimeType = chosen?.info?.mime?.takeIf { it != "*" },
            durationMs = chosen?.durationMs ?: resources.firstNotNullOfOrNull { it.durationMs },
            artist = shown(e.text("artist") ?: e.text("creator"), 120).orEmpty(),
            album = shown(e.text("album"), 120).orEmpty(),
            artUrl = art?.toString(),
            seekable = chosen?.info?.byteSeek != false,
        )
    }

    private fun kindOfMime(mime: String?): DlnaKind = when {
        mime == null -> DlnaKind.Other
        mime.startsWith("video/") -> DlnaKind.Video
        mime.startsWith("audio/") -> DlnaKind.Audio
        mime.startsWith("image/") -> DlnaKind.Image
        else -> DlnaKind.Other
    }

    /** [s] resolved against [base] when relative; null unless the result is an allowed http address. */
    private fun resolve(s: String, base: HttpUrl, allow: (HttpUrl) -> Boolean): HttpUrl? {
        if (s.isEmpty() || s.length > 4096) return null
        val url = if ("://" in s) {
            if (!s.startsWith("http://", ignoreCase = true)) return null
            s.toHttpUrlOrNull()
        } else {
            base.resolve(s)
        } ?: return null
        return url.takeIf(allow)
    }

    /**
     * UPnP's duration, H+:MM:SS with optional fractions (".mmm" or ".F0/F1"),
     * in milliseconds. Null for anything malformed or out of range.
     */
    fun durationMs(s: String): Long? {
        val m = Regex("^(\\d{1,6}):(\\d{1,2}):(\\d{1,2})(?:\\.(\\d{1,9})(?:/(\\d{1,9}))?)?$").matchEntire(s.trim()) ?: return null
        val h = m.groupValues[1].toLong()
        val min = m.groupValues[2].toLong()
        val sec = m.groupValues[3].toLong()
        if (min > 59 || sec > 59) return null
        val frac = m.groupValues[4]
        val denom = m.groupValues[5]
        val fracMs = when {
            frac.isEmpty() -> 0L
            denom.isNotEmpty() -> {
                val d = denom.toLong()
                val n = frac.toLong()
                if (d == 0L || n >= d) return null
                n * 1000 / d
            }
            else -> (frac + "00").take(3).toLong()
        }
        return ((h * 60 + min) * 60 + sec) * 1000 + fracMs
    }
}

/** A res element's protocolInfo: "http-get:*:video/mp4:DLNA.ORG_OP=01;...". */
data class ProtocolInfo(val protocol: String, val mime: String, val byteSeek: Boolean?) {
    companion object {
        fun parse(s: String): ProtocolInfo? {
            val parts = s.split(':', limit = 4)
            if (parts.size < 3) return null
            val mime = parts[2].trim().lowercase()
            // DLNA.ORG_OP=ab: a is time seek, b byte ranges. Missing means the server does not say.
            val op = parts.getOrNull(3)?.split(';')?.firstNotNullOfOrNull { f ->
                f.trim().takeIf { it.startsWith("DLNA.ORG_OP=", ignoreCase = true) }?.substringAfter('=')
            }
            val byteSeek = op?.takeIf { it.length == 2 && it.all { c -> c == '0' || c == '1' } }?.let { it[1] == '1' }
            return ProtocolInfo(parts[0].trim().lowercase(), mime, byteSeek)
        }
    }
}

/**
 * Paging through a folder: what to ask for next. Stops when the server sent
 * nothing, when it said how many there are and all have come, when it sent
 * fewer than asked without saying how many, or at [MAX_ENTRIES] rows (a
 * server that keeps answering cannot keep the app loading forever).
 */
object BrowsePaging {
    const val PAGE_SIZE = 100
    const val MAX_ENTRIES = 10_000

    fun next(start: Int, requested: Int, page: BrowsePage): Int? {
        val returned = page.returned
        if (returned <= 0) return null
        val next = start + returned
        if (next >= MAX_ENTRIES) return null
        if (page.total > 0) return next.takeIf { it < page.total }
        return next.takeIf { returned >= requested }
    }
}
