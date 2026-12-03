package io.github.pete_builds.vcrx.mobile.dlna

import java.net.NetworkInterface
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/**
 * Which addresses the app follows when another device on the home network
 * hands it one: a media server's description (LOCATION), its control URL, a
 * file's address (res) and its artwork (albumArtURI). Every one of them comes
 * from a device the app does not control, so each must be plain http to an
 * IP address on a private LAN: IPv4 RFC 1918 (10/8, 172.16/12, 192.168/16)
 * or link-local (169.254/16), IPv6 unique local (fc00::/7) or link-local
 * (fe80::/10). Never a name, which would need a DNS lookup that could answer
 * with anything; never loopback, which would reach services on this device;
 * never a public address, and never one of this device's own addresses
 * (a hostile server could otherwise point the player at a service on the
 * phone or TV through its LAN address). Copied, unchanged but for the package, in the TV
 * app (tv/.../dlna) and the phone app (android/.../dlna).
 */
object LanHosts {
    /** [url] as an HttpUrl when the app may follow it, else null. */
    fun allowedUrl(url: String): HttpUrl? {
        if (!url.startsWith("http://", ignoreCase = true)) return null
        val parsed = url.toHttpUrlOrNull() ?: return null
        return parsed.takeIf(::allowed)
    }

    /** Whether the app may follow [url]: plain http, no user name or password, a LAN address that is not this device's. */
    fun allowed(url: HttpUrl): Boolean =
        url.scheme == "http" && url.username.isEmpty() && url.password.isEmpty() && isLanAddress(url.host) && !isOwnAddress(url.host)

    /** This device's own addresses, read from its network interfaces; a test may replace it. */
    @Volatile
    var ownAddresses: () -> Set<String> = ::interfaceAddresses

    fun isOwnAddress(host: String): Boolean = ownAddresses().any { Ssdp.sameHost(host, it) }

    @Volatile
    private var cached: Pair<Long, Set<String>>? = null

    /** Every address on this device's interfaces, read again at most every 30 seconds. */
    fun interfaceAddresses(): Set<String> {
        val now = System.currentTimeMillis()
        cached?.let { (at, set) -> if (now - at < 30_000) return set }
        val set = runCatching {
            NetworkInterface.getNetworkInterfaces()?.toList().orEmpty()
                .flatMap { it.inetAddresses.toList() }
                .mapNotNull { it.hostAddress?.substringBefore('%') }
                .toSet()
        }.getOrDefault(emptySet())
        cached = now to set
        return set
    }

    /**
     * True for an IP address literal on a private LAN. Parsed by hand, byte by
     * byte, so nothing here ever asks DNS: a name, a short form such as
     * "10.1" or an octal-looking "010.0.0.1" is refused, not resolved.
     */
    fun isLanAddress(host: String): Boolean {
        val h = host.trim().removePrefix("[").removeSuffix("]")
        if (h.isEmpty()) return false
        ipv4(h)?.let { return lanV4(it) }
        val b = ipv6(h) ?: return false
        // ::ffff:a.b.c.d is an IPv4 address written as IPv6.
        if ((0 until 10).all { b[it] == 0 } && b[10] == 0xff && b[11] == 0xff) return lanV4(b.copyOfRange(12, 16))
        return (b[0] and 0xfe) == 0xfc || (b[0] == 0xfe && (b[1] and 0xc0) == 0x80)
    }

    private fun lanV4(b: IntArray): Boolean =
        b[0] == 10 ||
            (b[0] == 172 && b[1] in 16..31) ||
            (b[0] == 192 && b[1] == 168) ||
            (b[0] == 169 && b[1] == 254)

    /** Four decimal parts, 0 to 255, no leading zeros; anything else is not an IPv4 literal. */
    internal fun ipv4(s: String): IntArray? {
        val parts = s.split('.')
        if (parts.size != 4) return null
        val out = IntArray(4)
        for ((i, p) in parts.withIndex()) {
            if (p.isEmpty() || p.length > 3 || !p.all { it in '0'..'9' }) return null
            if (p.length > 1 && p[0] == '0') return null
            val v = p.toInt()
            if (v > 255) return null
            out[i] = v
        }
        return out
    }

    /** 16 bytes for an IPv6 literal (with :: and an optional dotted IPv4 tail), else null. No zone ids. */
    internal fun ipv6(s: String): IntArray? {
        if (s.length > 45 || ':' !in s || '%' in s) return null
        val halves = s.split("::")
        if (halves.size > 2) return null
        fun groups(part: String, allowV4Tail: Boolean): List<Int>? {
            if (part.isEmpty()) return emptyList()
            val out = mutableListOf<Int>()
            val fields = part.split(':')
            for ((i, f) in fields.withIndex()) {
                if (allowV4Tail && i == fields.lastIndex && '.' in f) {
                    val v4 = ipv4(f) ?: return null
                    out += (v4[0] shl 8) or v4[1]
                    out += (v4[2] shl 8) or v4[3]
                    continue
                }
                if (f.isEmpty() || f.length > 4 || !f.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }) return null
                out += f.toInt(16)
            }
            return out
        }
        val head = groups(halves[0], allowV4Tail = halves.size == 1) ?: return null
        val tail = if (halves.size == 2) groups(halves[1], allowV4Tail = true) ?: return null else emptyList()
        val all = if (halves.size == 2) {
            if (head.size + tail.size > 7) return null
            head + List(8 - head.size - tail.size) { 0 } + tail
        } else {
            head
        }
        if (all.size != 8) return null
        return IntArray(16) { i -> if (i % 2 == 0) all[i / 2] shr 8 else all[i / 2] and 0xff }
    }
}
