package io.github.pete_builds.vcrx.mobile.dlna

import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetSocketAddress
import java.net.SocketTimeoutException
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/** One answer to the app's search: where the device's description is, and what it says it is. */
data class SsdpReply(val location: String, val st: String = "", val usn: String = "", val server: String = "")

/**
 * SSDP, the way UPnP devices are found: the app sends M-SEARCH to the
 * multicast group and each media server answers it directly (unicast), so
 * the app never joins the group and needs no multicast lock. Answers come
 * from any device on the network, so each is read with limits and checked.
 */
object Ssdp {
    const val GROUP = "239.255.255.250"
    const val PORT = 1900
    const val MEDIA_SERVER = "urn:schemas-upnp-org:device:MediaServer:1"

    /** Larger than any real answer; a bigger datagram is ignored. */
    const val MAX_PACKET = 2048

    /** At most this many devices from one search, so a flood of answers costs little. */
    const val MAX_DEVICES = 16

    /**
     * The M-SEARCH the app sends: no USER-AGENT or any other line that would
     * name the app or the device it runs on.
     */
    fun search(st: String = MEDIA_SERVER, mx: Int = 2): ByteArray =
        (
            "M-SEARCH * HTTP/1.1\r\n" +
                "HOST: $GROUP:$PORT\r\n" +
                "MAN: \"ssdp:discover\"\r\n" +
                "MX: $mx\r\n" +
                "ST: $st\r\n" +
                "\r\n"
            ).toByteArray(Charsets.US_ASCII)

    /**
     * Reads an answer: "HTTP/1.1 200 OK" then headers, names in any case. Null
     * for anything else (a NOTIFY, another device's M-SEARCH, junk, a packet
     * over [MAX_PACKET], one with no LOCATION).
     */
    fun parse(data: ByteArray, length: Int = data.size): SsdpReply? {
        if (length <= 0 || length > MAX_PACKET || length > data.size) return null
        val text = String(data, 0, length, Charsets.ISO_8859_1)
        val lines = text.split("\r\n", "\n")
        val status = lines.firstOrNull()?.trim() ?: return null
        if (!Regex("^HTTP/1\\.[01] 200( .*)?$", RegexOption.IGNORE_CASE).matches(status)) return null
        val headers = HashMap<String, String>()
        for (line in lines.drop(1)) {
            if (line.isEmpty()) break
            val colon = line.indexOf(':')
            if (colon <= 0) continue
            val name = line.substring(0, colon).trim().uppercase()
            if (name !in headers) headers[name] = line.substring(colon + 1).trim()
        }
        val location = headers["LOCATION"]?.takeIf { it.isNotEmpty() } ?: return null
        return SsdpReply(location, headers["ST"].orEmpty(), headers["USN"].orEmpty(), shown(headers["SERVER"]).orEmpty())
    }

    /**
     * The description address to fetch for [reply], received from [sender]
     * (the datagram's source address): only a LAN address ([LanHosts]), and
     * only on the device that answered, so one device cannot send the app to
     * another. Null when either check fails.
     */
    fun location(reply: SsdpReply, sender: String, allow: (HttpUrl) -> Boolean = LanHosts::allowed): HttpUrl? {
        if (!reply.location.startsWith("http://", ignoreCase = true)) return null
        val url = reply.location.toHttpUrlOrNull() ?: return null
        if (!allow(url)) return null
        return url.takeIf { sameHost(it.host, sender) }
    }

    internal fun sameHost(a: String, b: String): Boolean {
        val x = a.removePrefix("[").removeSuffix("]").lowercase()
        val y = b.removePrefix("/").substringBefore('%').removePrefix("[").removeSuffix("]").lowercase()
        if (x == y) return true
        val bx = LanHosts.ipv4(x) ?: LanHosts.ipv6(x)
        val by = LanHosts.ipv4(y) ?: LanHosts.ipv6(y)
        return bx != null && by != null && bx.contentEquals(by)
    }
}

/**
 * Sends the search and gathers answers for [windowMs]. [target] is the
 * multicast group normally; a test or a check against one known server
 * passes that server's address, since SSDP answers a unicast M-SEARCH too.
 * Blocking: call it off the main thread.
 */
class SsdpSearcher(
    private val target: InetSocketAddress = InetSocketAddress(Ssdp.GROUP, Ssdp.PORT),
    private val windowMs: Long = 3_000,
    private val repeats: Int = 3,
    private val allow: (HttpUrl) -> Boolean = LanHosts::allowed,
) {
    /** The description addresses found, one per device (LOCATION), with what each answered. */
    fun search(): List<Pair<HttpUrl, SsdpReply>> {
        val found = LinkedHashMap<String, Pair<HttpUrl, SsdpReply>>()
        DatagramSocket().use { socket ->
            val message = Ssdp.search()
            val buf = ByteArray(Ssdp.MAX_PACKET + 1)
            val start = System.currentTimeMillis()
            val deadline = start + windowMs
            val gap = (windowMs / (repeats * 3)).coerceAtLeast(100)
            var sent = 0
            var nextSend = start
            var packets = 0
            while (true) {
                val now = System.currentTimeMillis()
                if (now >= deadline) break
                if (sent < repeats && now >= nextSend) {
                    runCatching { socket.send(DatagramPacket(message, message.size, target)) }
                    sent++
                    nextSend = now + gap
                }
                val wait = (if (sent < repeats) nextSend else deadline) - System.currentTimeMillis()
                socket.soTimeout = wait.coerceIn(1, windowMs).toInt()
                val packet = DatagramPacket(buf, buf.size)
                try {
                    socket.receive(packet)
                } catch (_: SocketTimeoutException) {
                    continue
                }
                // A flood of answers stops the search early rather than holding the app.
                if (++packets > MAX_PACKETS) break
                val reply = Ssdp.parse(packet.data, packet.length) ?: continue
                val sender = packet.address?.hostAddress ?: continue
                val url = Ssdp.location(reply, sender, allow) ?: continue
                val key = url.toString()
                if (key !in found && found.size < Ssdp.MAX_DEVICES) found[key] = url to reply
            }
        }
        return found.values.toList()
    }

    private companion object {
        const val MAX_PACKETS = 256
    }
}
