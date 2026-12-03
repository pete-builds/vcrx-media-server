package io.github.pete_builds.vcrx.mobile.dlna

import okhttp3.HttpUrl
import org.w3c.dom.Element

/**
 * A media server on the home network, as its description says: the name to
 * show, its icon, and where to send ContentDirectory Browse requests.
 */
data class DlnaDevice(
    /** The device's UDN ("uuid:..."), or its LOCATION when it gives none. Unique per server. */
    val udn: String,
    val friendlyName: String,
    val manufacturer: String = "",
    val modelName: String = "",
    /** The description's address (LOCATION). */
    val location: String,
    /** The ContentDirectory control URL, on the same host as [location]. */
    val controlUrl: String,
    /** The ContentDirectory type the device advertises (version 1 or later), for SOAPACTION. */
    val serviceType: String = CONTENT_DIRECTORY_1,
    /** An icon on a LAN address, or null. */
    val iconUrl: String? = null,
) {
    companion object {
        const val CONTENT_DIRECTORY_1 = "urn:schemas-upnp-org:service:ContentDirectory:1"
    }
}

/** Reads a UPnP device description (the XML at LOCATION). */
object DeviceDescription {
    /** How deep embedded devices (deviceList) are searched for a media server. */
    private const val MAX_DEPTH = 3

    /**
     * The media server described by [xml], fetched from [location], or null
     * when it offers no ContentDirectory this app can reach. URLs resolve
     * against URLBase when it is allowed, else [location]; the control URL
     * must be on [location]'s own host, and the icon on a LAN address.
     */
    fun parse(xml: String, location: HttpUrl, allow: (HttpUrl) -> Boolean = LanHosts::allowed): DlnaDevice? {
        val root = SafeXml.parse(xml)
        if (root.local != "root") return null
        val base = root.text("URLBase")?.let { location.resolve(it) }?.takeIf(allow) ?: location
        val top = root.child("device") ?: return null
        val (device, service) = find(top, 0) ?: return null
        val control = service.text("controlURL")?.let { base.resolve(it) } ?: return null
        if (!allow(control) || !Ssdp.sameHost(control.host, location.host)) return null
        val type = service.text("serviceType") ?: return null
        val name = shown(device.text("friendlyName"), 80)
            ?: shown(device.text("modelName"), 80)
            ?: location.host
        return DlnaDevice(
            udn = shown(device.text("UDN"), 128) ?: location.toString(),
            friendlyName = name,
            manufacturer = shown(device.text("manufacturer"), 80).orEmpty(),
            modelName = shown(device.text("modelName"), 80).orEmpty(),
            location = location.toString(),
            controlUrl = control.toString(),
            serviceType = type,
            iconUrl = icon(device, base, allow),
        )
    }

    /** The first device, depth first, with a ContentDirectory service; with that service. */
    private fun find(device: Element, depth: Int): Pair<Element, Element>? {
        val service = device.child("serviceList")?.children("service")?.firstOrNull { s ->
            s.text("serviceType")?.let(::isContentDirectory) == true
        }
        if (service != null) return device to service
        if (depth >= MAX_DEPTH) return null
        for (child in device.child("deviceList")?.children("device").orEmpty()) {
            find(child, depth + 1)?.let { return it }
        }
        return null
    }

    /** urn:schemas-upnp-org:service:ContentDirectory:N for any N of 1 or more; every version answers a version 1 Browse. */
    fun isContentDirectory(type: String): Boolean {
        val prefix = "urn:schemas-upnp-org:service:ContentDirectory:"
        if (!type.startsWith(prefix)) return false
        val digits = type.removePrefix(prefix)
        // ASCII digits only: toIntOrNull also reads other scripts' digits, which SOAPACTION cannot carry.
        if (digits.isEmpty() || digits.length > 4 || !digits.all { it in '0'..'9' }) return false
        val v = digits.toInt()
        return v >= 1
    }

    /** The PNG or JPEG icon closest to 120 px that is at least 32 px and on a LAN address. */
    private fun icon(device: Element, base: HttpUrl, allow: (HttpUrl) -> Boolean): String? {
        data class Icon(val url: HttpUrl, val size: Int, val png: Boolean)
        val icons = device.child("iconList")?.children("icon").orEmpty().mapNotNull { e ->
            val mime = e.text("mimetype")?.lowercase().orEmpty()
            if (mime != "image/png" && mime != "image/jpeg") return@mapNotNull null
            val size = e.text("width")?.toIntOrNull() ?: 0
            if (size < 32) return@mapNotNull null
            val url = e.text("url")?.let { base.resolve(it) }?.takeIf(allow) ?: return@mapNotNull null
            Icon(url, size, mime == "image/png")
        }
        return icons.minWithOrNull(compareBy<Icon>({ kotlin.math.abs(it.size - 120) }, { !it.png }))?.url?.toString()
    }
}
