package io.github.pete_builds.vcrx.mobile.discovery

import io.github.pete_builds.vcrx.mobile.dlna.LanHosts

/**
 * One VCRX server found on the home network over mDNS (_vcrx._tcp): its
 * stable [id] and [name] from its TXT record, and where to reach it.
 * [serviceName] is the mDNS instance name, for when the network says it has
 * gone.
 */
data class FoundServer(
    val id: String,
    val name: String,
    val host: String,
    val port: Int,
    val version: String,
    val serviceName: String,
) {
    /** What the address box gets, as if typed: host:port, an IPv6 host in brackets. */
    val address: String get() = if (':' in host) "[$host]:$port" else "$host:$port"
}

/**
 * The rules for what discovery may list, with no Android in them so they are
 * unit tested: a server is listed only when its TXT record is VCRX's (an id
 * of 32 hex digits, path "/"), its port is a port, and its address passes the
 * same LAN-only rule as Home network ([LanHosts]: a private or link-local IP
 * literal that is not this device's own). One server found twice, on two
 * networks or under two names, is listed once, by id. Copied, unchanged but
 * for the package, in the TV app (tv/.../discovery) and the phone app
 * (android/.../discovery).
 */
object FoundServers {
    const val SERVICE_TYPE = "_vcrx._tcp"

    /**
     * Reads one resolved service: [hosts] are its addresses as text, [port]
     * its SRV port, [txt] its TXT record. Null when it is not a VCRX server
     * this app may connect to.
     */
    fun fromService(serviceName: String, hosts: List<String>, port: Int, txt: Map<String, ByteArray?>): FoundServer? {
        val attrs = txt.entries.associate { (k, v) -> k.lowercase() to v?.toString(Charsets.UTF_8) }
        val id = attrs["id"]?.trim() ?: return null
        if (!isServerId(id)) return null
        val path = attrs["path"]?.trim()
        if (path != null && path != "/" && path != "") return null
        if (port !in 1..65535) return null
        val host = hosts.map { it.substringBefore('%').trim() }
            .filter { LanHosts.isLanAddress(it) && !LanHosts.isOwnAddress(it) }
            // IPv4 first: the server is advertised over IPv4.
            .sortedBy { ':' in it }
            .firstOrNull() ?: return null
        val name = clean(attrs["name"]).ifEmpty { clean(serviceName) }.ifEmpty { "VCRX" }
        return FoundServer(id = id, name = name, host = host, port = port, version = clean(attrs["version"]).take(32), serviceName = serviceName)
    }

    /** [list] with [server] in it: a server with the same id is replaced, and the list is in name order. */
    fun add(list: List<FoundServer>, server: FoundServer): List<FoundServer> =
        (list.filter { it.id != server.id } + server).sortedWith(compareBy(String.CASE_INSENSITIVE_ORDER, FoundServer::name).thenBy { it.address })

    /** [list] without what was found under [serviceName], once the network says it has gone. */
    fun lost(list: List<FoundServer>, serviceName: String): List<FoundServer> = list.filter { it.serviceName != serviceName }

    /** 32 lowercase hex digits, as the server makes its id. */
    fun isServerId(s: String): Boolean = s.length == 32 && s.all { it in '0'..'9' || it in 'a'..'f' }

    /** A name for the screen: no control characters, at most 64 characters. */
    private fun clean(s: String?): String = s.orEmpty().filterNot { it.isISOControl() }.trim().take(64).trim()
}
