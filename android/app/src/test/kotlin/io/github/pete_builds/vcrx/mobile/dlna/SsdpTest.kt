package io.github.pete_builds.vcrx.mobile.dlna

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SsdpTest {
    private fun bytes(s: String) = s.toByteArray(Charsets.ISO_8859_1)

    @Test
    fun theSearchAsksForMediaServersAndNamesNothing() {
        val m = String(Ssdp.search(), Charsets.US_ASCII)
        assertEquals(
            "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\n" +
                "ST: urn:schemas-upnp-org:device:MediaServer:1\r\n\r\n",
            m,
        )
        assertFalse(m.contains("VCRX", ignoreCase = true))
        assertFalse(m.contains("USER-AGENT", ignoreCase = true))
    }

    @Test
    fun aReplyIsReadWithHeadersInAnyCase() {
        val r = Ssdp.parse(
            bytes(
                "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nlocation: http://192.168.1.20:3751/dlna/device.xml\r\n" +
                    "Server: linux/1.0 UPnP/1.0 VCRX/0.9.0\r\nST: urn:schemas-upnp-org:device:MediaServer:1\r\n" +
                    "USN: uuid:abc::urn:schemas-upnp-org:device:MediaServer:1\r\n\r\n",
            ),
        )!!
        assertEquals("http://192.168.1.20:3751/dlna/device.xml", r.location)
        assertEquals("linux/1.0 UPnP/1.0 VCRX/0.9.0", r.server)
        assertEquals("urn:schemas-upnp-org:device:MediaServer:1", r.st)
        assertEquals("uuid:abc::urn:schemas-upnp-org:device:MediaServer:1", r.usn)
        // Bare newlines, as some devices send.
        assertEquals("http://192.168.1.9/d.xml", Ssdp.parse(bytes("HTTP/1.0 200 OK\nLOCATION: http://192.168.1.9/d.xml\n\n"))!!.location)
    }

    @Test
    fun anythingButAnAnswerWithALocationIsIgnored() {
        assertNull(Ssdp.parse(bytes("NOTIFY * HTTP/1.1\r\nLOCATION: http://192.168.1.9/d.xml\r\n\r\n")))
        assertNull(Ssdp.parse(bytes("M-SEARCH * HTTP/1.1\r\nST: ssdp:all\r\n\r\n")))
        assertNull(Ssdp.parse(bytes("HTTP/1.1 404 Not Found\r\nLOCATION: http://192.168.1.9/d.xml\r\n\r\n")))
        assertNull(Ssdp.parse(bytes("HTTP/1.1 200 OK\r\nST: x\r\n\r\n")))
        assertNull(Ssdp.parse(bytes("HTTP/1.1 200 OK\r\nLOCATION:\r\n\r\n")))
        assertNull(Ssdp.parse(ByteArray(0)))
        assertNull(Ssdp.parse(bytes("\u0000\u0001garbage")))
        // Over the packet limit: ignored whole, never half read.
        val huge = "HTTP/1.1 200 OK\r\nLOCATION: http://192.168.1.9/d.xml\r\nX: " + "a".repeat(Ssdp.MAX_PACKET) + "\r\n\r\n"
        assertNull(Ssdp.parse(bytes(huge)))
        // The length given is what was received, never past the buffer.
        assertNull(Ssdp.parse(bytes("HTTP/1.1 200 OK\r\n"), 9999))
    }

    @Test
    fun theFirstOfARepeatedHeaderWinsAndTheServerLineIsCleaned() {
        val r = Ssdp.parse(bytes("HTTP/1.1 200 OK\r\nLOCATION: http://192.168.1.9/a.xml\r\nLOCATION: http://192.168.1.10/b.xml\r\nSERVER: a\u0007b\r\n\r\n"))!!
        assertEquals("http://192.168.1.9/a.xml", r.location)
        assertEquals("ab", r.server)
    }

    @Test
    fun theLocationMustBeALanAddressOnTheDeviceThatAnswered() {
        val r = SsdpReply("http://192.168.1.20:3751/dlna/device.xml")
        assertEquals("http://192.168.1.20:3751/dlna/device.xml", Ssdp.location(r, "192.168.1.20").toString())
        assertEquals("http://192.168.1.20:3751/dlna/device.xml", Ssdp.location(r, "/192.168.1.20").toString())
        // Another device's address, as if one device could send the app to the router.
        assertNull(Ssdp.location(r, "192.168.1.21"))
        // Not a LAN address, even from the device itself.
        assertNull(Ssdp.location(SsdpReply("http://8.8.8.8/d.xml"), "8.8.8.8"))
        assertNull(Ssdp.location(SsdpReply("http://127.0.0.1:3750/d.xml"), "127.0.0.1"))
        assertNull(Ssdp.location(SsdpReply("http://nas.local/d.xml"), "192.168.1.20"))
        assertNull(Ssdp.location(SsdpReply("https://192.168.1.20/d.xml"), "192.168.1.20"))
        assertNull(Ssdp.location(SsdpReply("file:///etc/hosts"), "192.168.1.20"))
    }

    @Test
    fun sameHostComparesAddressesNotSpellings() {
        assertTrue(Ssdp.sameHost("fd00::1", "fd00:0:0:0:0:0:0:1"))
        assertTrue(Ssdp.sameHost("fe80::1", "fe80::1%wlan0"))
        assertFalse(Ssdp.sameHost("192.168.1.2", "192.168.1.20"))
    }
}
