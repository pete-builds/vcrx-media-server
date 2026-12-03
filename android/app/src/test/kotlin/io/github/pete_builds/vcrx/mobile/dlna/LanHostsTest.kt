package io.github.pete_builds.vcrx.mobile.dlna

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LanHostsTest {
    @Test
    fun privateAndLinkLocalAddressesPass() {
        for (h in listOf(
            "10.0.0.5", "10.255.255.255", "172.16.0.1", "172.31.255.255", "192.168.1.20", "192.168.0.1",
            "169.254.1.1", "fd12:3456::1", "fc00::1", "fe80::1", "FE80::abcd", "[fd00::5]", "::ffff:192.168.1.5",
        )) {
            assertTrue(h, LanHosts.isLanAddress(h))
        }
    }

    @Test
    fun everythingElseIsRefused() {
        for (h in listOf(
            // Public, loopback, unspecified, CGNAT and Tailscale, multicast, just outside the private ranges.
            "8.8.8.8", "127.0.0.1", "0.0.0.0", "100.64.0.1", "239.255.255.250", "172.15.255.255", "172.32.0.0",
            "11.0.0.1", "192.169.0.1", "169.253.0.1", "::1", "::", "2001:db8::1", "ff02::c", "::ffff:8.8.8.8",
            // Names are never resolved, so never trusted.
            "nas", "nas.local", "localhost", "example.com", "192.168.1.20.example.com",
            // Forms a resolver might read as an address, and junk.
            "010.0.0.1", "0x0a.0.0.1", "10.1", "10.0.0", "192.168.1.256", "192.168.1.5.", " ", "", "fe80::1%wlan0",
            "1:2:3:4:5:6:7:8:9", "fd00:::1", "fd00::1::2", "12345::1", "fd00::g",
        )) {
            assertFalse(h, LanHosts.isLanAddress(h))
        }
    }

    @Test
    fun onlyPlainHttpUrlsToLanAddressesAreFollowed() {
        assertEquals("http://192.168.1.20:8200/MediaItems/1.mp3", LanHosts.allowedUrl("http://192.168.1.20:8200/MediaItems/1.mp3").toString())
        assertEquals("http://[fd00::5]:8200/x", LanHosts.allowedUrl("http://[fd00::5]:8200/x").toString())
        assertNull(LanHosts.allowedUrl("https://192.168.1.20/x"))
        assertNull(LanHosts.allowedUrl("ftp://192.168.1.20/x"))
        assertNull(LanHosts.allowedUrl("file:///etc/passwd"))
        assertNull(LanHosts.allowedUrl("http://user:secret@192.168.1.20/x"))
        assertNull(LanHosts.allowedUrl("http://127.0.0.1:3750/api/v1/me"))
        assertNull(LanHosts.allowedUrl("http://media.example.com/x"))
        assertNull(LanHosts.allowedUrl("//192.168.1.20/x"))
        assertNull(LanHosts.allowedUrl("not a url"))
    }

    @Test
    fun thisDevicesOwnAddressesAreRefused() {
        val before = LanHosts.ownAddresses
        try {
            LanHosts.ownAddresses = { setOf("192.168.1.30", "fd00:0:0:0:0:0:0:7") }
            assertNull(LanHosts.allowedUrl("http://192.168.1.30:8080/admin"))
            assertNull(LanHosts.allowedUrl("http://[fd00::7]:8080/x"))
            assertEquals("http://192.168.1.31/x", LanHosts.allowedUrl("http://192.168.1.31/x").toString())
        } finally {
            LanHosts.ownAddresses = before
        }
        // The real list is read from the interfaces, loopback among them.
        assertTrue(LanHosts.interfaceAddresses().any { it == "127.0.0.1" || it == "0:0:0:0:0:0:0:1" })
    }

    @Test
    fun ipv6ParsesWithCompressionAndAnIpv4Tail() {
        val b = LanHosts.ipv6("fd00::192.168.1.5")!!
        assertEquals(listOf(0xfd, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 192, 168, 1, 5), b.toList())
        assertEquals(16, LanHosts.ipv6("1:2:3:4:5:6:7:8")!!.size)
        assertNull(LanHosts.ipv6("1:2:3:4:5:6:7"))
        assertNull(LanHosts.ipv6("1.2.3.4"))
    }
}
