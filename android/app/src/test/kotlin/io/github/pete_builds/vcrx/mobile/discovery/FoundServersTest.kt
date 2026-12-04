package io.github.pete_builds.vcrx.mobile.discovery

import io.github.pete_builds.vcrx.mobile.dlna.LanHosts
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class FoundServersTest {
    private val id = "0123456789abcdef0123456789abcdef"
    private val other = "fedcba9876543210fedcba9876543210"

    private fun txt(vararg pairs: Pair<String, String?>): Map<String, ByteArray?> = pairs.associate { (k, v) -> k to v?.toByteArray() }

    private fun vcrx(name: String = "Den", id: String = this.id) =
        txt("name" to name, "id" to id, "version" to "1.2.3", "port" to "3750", "path" to "/")

    private val savedOwn = LanHosts.ownAddresses

    @Before
    fun noOwnAddresses() {
        LanHosts.ownAddresses = { setOf("192.168.1.99") }
    }

    @After
    fun restore() {
        LanHosts.ownAddresses = savedOwn
    }

    @Test
    fun aVcrxServerOnTheLanIsListed() {
        val s = FoundServers.fromService("Den (012345)", listOf("10.0.0.5"), 3750, vcrx())
        assertNotNull(s)
        assertEquals(FoundServer(id = id, name = "Den", host = "10.0.0.5", port = 3750, version = "1.2.3", serviceName = "Den (012345)"), s)
        assertEquals("10.0.0.5:3750", s!!.address)
        // TXT keys in any case; no name falls back to the instance name.
        val upper = FoundServers.fromService("Den (012345)", listOf("10.0.0.5"), 3750, txt("ID" to id, "Path" to "/"))
        assertEquals("Den (012345)", upper?.name)
        // An IPv6 link-local or unique local address is bracketed, and IPv4 wins when both are there.
        assertEquals("[fd00::5]:3750", FoundServers.fromService("x", listOf("fd00::5"), 3750, vcrx())?.address)
        assertEquals("10.0.0.5", FoundServers.fromService("x", listOf("fe80::1%wlan0", "10.0.0.5"), 3750, vcrx())?.host)
        assertEquals("fe80::1", FoundServers.fromService("x", listOf("fe80::1%wlan0"), 3750, vcrx())?.host)
    }

    @Test
    fun onlyLanAddressesThatAreNotThisDevicePass() {
        for (host in listOf(
            "8.8.8.8", "127.0.0.1", "100.64.0.1", "192.0.2.10", "2001:db8::1", "::1", "nas.local", "nas", "", "192.168.1.99",
        )) {
            assertNull(host, FoundServers.fromService("x", listOf(host), 3750, vcrx()))
        }
        // The control: the same advert on a LAN address passes.
        assertNotNull(FoundServers.fromService("x", listOf("10.0.0.5"), 3750, vcrx()))
        // A public address beside a LAN one: the LAN one is used.
        assertEquals("172.16.0.1", FoundServers.fromService("x", listOf("8.8.8.8", "172.16.0.1"), 3750, vcrx())?.host)
    }

    @Test
    fun notVcrxIsNotListed() {
        val lan = listOf("10.0.0.5")
        assertNull("no TXT", FoundServers.fromService("x", lan, 3750, emptyMap()))
        assertNull("no id", FoundServers.fromService("x", lan, 3750, txt("name" to "Den")))
        assertNull("id without a value", FoundServers.fromService("x", lan, 3750, txt("id" to null)))
        for (bad in listOf("", "0123", id.uppercase(), id + "0", id.dropLast(1) + "g", "../../etc/passwd")) {
            assertNull("id $bad", FoundServers.fromService("x", lan, 3750, vcrx(id = bad)))
        }
        assertNull("another path", FoundServers.fromService("x", lan, 3750, vcrx() + txt("path" to "/vcrx")))
        assertNull("port 0", FoundServers.fromService("x", lan, 0, vcrx()))
        assertNull("port too big", FoundServers.fromService("x", lan, 65536, vcrx()))
        assertNull("no address", FoundServers.fromService("x", emptyList(), 3750, vcrx()))
    }

    @Test
    fun namesAreCleanedAndCut() {
        val s = FoundServers.fromService("x", listOf("10.0.0.5"), 3750, vcrx(name = "  Den\u0000\nTV " + "a".repeat(100)))
        assertEquals(64, s!!.name.length)
        assertTrue(s.name.startsWith("DenTV a"))
        assertFalse(s.name.any { it.isISOControl() })
        assertEquals("VCRX", FoundServers.fromService("\u0001", listOf("10.0.0.5"), 3750, txt("id" to id))?.name)
    }

    @Test
    fun oneServerIsListedOnceByIdAndInNameOrder() {
        val den = FoundServers.fromService("Den (012345)", listOf("10.0.0.5"), 3750, vcrx("Den"))!!
        val attic = FoundServers.fromService("attic (fedcba)", listOf("192.168.1.6"), 3750, vcrx("attic", other))!!
        var list = FoundServers.add(emptyList(), den)
        list = FoundServers.add(list, attic)
        assertEquals(listOf("attic", "Den"), list.map { it.name })
        // The same server found again on another address (a second network)
        // replaces itself rather than showing twice.
        val denAgain = den.copy(host = "192.168.1.15", serviceName = "Den (012345)")
        list = FoundServers.add(list, denAgain)
        assertEquals(2, list.size)
        assertEquals("192.168.1.15", list.single { it.id == id }.host)
        // Gone from the network: dropped by its instance name.
        list = FoundServers.lost(list, "attic (fedcba)")
        assertEquals(listOf(id), list.map { it.id })
        assertEquals(list, FoundServers.lost(list, "never seen"))
    }
}
