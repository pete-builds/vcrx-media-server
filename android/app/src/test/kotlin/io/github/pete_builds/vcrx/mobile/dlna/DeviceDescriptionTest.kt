package io.github.pete_builds.vcrx.mobile.dlna

import okhttp3.HttpUrl.Companion.toHttpUrl
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class DeviceDescriptionTest {
    private val location = "http://192.168.1.20:8200/rootDesc.xml".toHttpUrl()

    private fun desc(device: String, extra: String = "") = """<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">$extra<specVersion><major>1</major><minor>0</minor></specVersion>
<device>$device</device></root>"""

    private val nas = """
<deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
<friendlyName>Living Room NAS</friendlyName><manufacturer>Example</manufacturer><modelName>ExampleDLNA</modelName>
<UDN>uuid:4d696e69-444c-164e-9d41-b827eb000001</UDN>
<iconList>
<icon><mimetype>image/png</mimetype><width>48</width><height>48</height><depth>24</depth><url>/icons/sm.png</url></icon>
<icon><mimetype>image/png</mimetype><width>120</width><height>120</height><depth>24</depth><url>/icons/lrg.png</url></icon>
<icon><mimetype>image/bmp</mimetype><width>120</width><height>120</height><depth>24</depth><url>/icons/lrg.bmp</url></icon>
</iconList>
<serviceList>
<service><serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType><controlURL>/ctl/ConnectionMgr</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType><serviceId>urn:upnp-org:serviceId:ContentDirectory</serviceId>
<controlURL>/ctl/ContentDir</controlURL><eventSubURL>/evt/ContentDir</eventSubURL><SCPDURL>/ContentDir.xml</SCPDURL></service>
</serviceList>"""

    @Test
    fun aMediaServerIsRead() {
        val d = DeviceDescription.parse(desc(nas), location)!!
        assertEquals("uuid:4d696e69-444c-164e-9d41-b827eb000001", d.udn)
        assertEquals("Living Room NAS", d.friendlyName)
        assertEquals("ExampleDLNA", d.modelName)
        assertEquals("http://192.168.1.20:8200/ctl/ContentDir", d.controlUrl)
        assertEquals("urn:schemas-upnp-org:service:ContentDirectory:1", d.serviceType)
        // The PNG nearest 120 px; the BMP is skipped.
        assertEquals("http://192.168.1.20:8200/icons/lrg.png", d.iconUrl)
        assertEquals(location.toString(), d.location)
    }

    @Test
    fun vcrxsOwnDescriptionIsRead() {
        // The shape server/internal/dlna/desc.go writes.
        val vcrx = """<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:dlna="urn:schemas-dlna-org:device-1-0">
<specVersion><major>1</major><minor>0</minor></specVersion>
<device>
<deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
<friendlyName>VCRX</friendlyName><manufacturer>VCRX</manufacturer><modelName>VCRX Media Server</modelName>
<UDN>uuid:1b4e28ba-2fa1-11d2-883f-0016d3cca427</UDN>
<dlna:X_DLNADOC>DMS-1.50</dlna:X_DLNADOC>
<iconList><icon><mimetype>image/png</mimetype><width>64</width><height>64</height><depth>32</depth><url>/dlna/icon/64.png</url></icon></iconList>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType><serviceId>urn:upnp-org:serviceId:ContentDirectory</serviceId><SCPDURL>/dlna/scpd/cds</SCPDURL><controlURL>/dlna/control/cds</controlURL><eventSubURL>/dlna/event/cds</eventSubURL></service></serviceList>
</device></root>"""
        val d = DeviceDescription.parse(vcrx, "http://192.168.1.20:3751/dlna/device.xml".toHttpUrl())!!
        assertEquals("VCRX", d.manufacturer)
        assertEquals("http://192.168.1.20:3751/dlna/control/cds", d.controlUrl)
    }

    @Test
    fun anEmbeddedMediaServerAndLaterContentDirectoryVersionsAreFound() {
        val embedded = desc(
            """<deviceType>urn:schemas-upnp-org:device:Basic:1</deviceType><friendlyName>Box</friendlyName>
<deviceList><device><friendlyName>Box media</friendlyName><UDN>uuid:inner</UDN>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:3</serviceType><controlURL>cd</controlURL></service></serviceList>
</device></deviceList>""",
        )
        val d = DeviceDescription.parse(embedded, location)!!
        assertEquals("Box media", d.friendlyName)
        assertEquals("uuid:inner", d.udn)
        assertEquals("urn:schemas-upnp-org:service:ContentDirectory:3", d.serviceType)
        assertEquals("http://192.168.1.20:8200/cd", d.controlUrl)
    }

    @Test
    fun noContentDirectoryIsNoMediaServer() {
        val router = desc("<friendlyName>Router</friendlyName><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/c</controlURL></service></serviceList>")
        assertNull(DeviceDescription.parse(router, location))
        assertNull(DeviceDescription.parse(desc(nas.replace("ContentDirectory:1", "ContentDirectory:0")), location))
        assertNull(DeviceDescription.parse("<other/>", location))
        assertFalse(DeviceDescription.isContentDirectory("urn:schemas-upnp-org:service:ContentDirectory:x"))
        assertTrue(DeviceDescription.isContentDirectory("urn:schemas-upnp-org:service:ContentDirectory:2"))
        // Digits from other scripts parse as numbers but cannot go in SOAPACTION.
        assertFalse(DeviceDescription.isContentDirectory("urn:schemas-upnp-org:service:ContentDirectory:\u0661"))
        assertFalse(DeviceDescription.isContentDirectory("urn:schemas-upnp-org:service:ContentDirectory:"))
        assertFalse(DeviceDescription.isContentDirectory("urn:schemas-upnp-org:service:ContentDirectory:99999999999"))
        assertNull(DeviceDescription.parse(desc(nas.replace("ContentDirectory:1", "ContentDirectory:\u0661")), location))
    }

    @Test
    fun theControlUrlMustStayOnTheDevice() {
        // Elsewhere on the LAN, on the internet, or on this phone: the device is left out.
        for (control in listOf("http://192.168.1.1/ctl", "http://8.8.8.8/ctl", "http://127.0.0.1:3750/ctl", "https://192.168.1.20/ctl")) {
            assertNull(control, DeviceDescription.parse(desc(nas.replace("/ctl/ContentDir", control)), location))
        }
    }

    @Test
    fun aUrlBaseOffTheLanIsIgnoredAndBadIconsAreDropped() {
        val d = DeviceDescription.parse(desc(nas.replace("/icons/lrg.png", "http://8.8.8.8/i.png").replace("/icons/sm.png", "http://8.8.4.4/i.png"), "<URLBase>http://8.8.8.8/</URLBase>"), location)!!
        assertEquals("http://192.168.1.20:8200/ctl/ContentDir", d.controlUrl)
        assertNull(d.iconUrl)
    }

    @Test
    fun hostileNamesAreTrimmedAndAMissingNameFallsBack() {
        val long = "N".repeat(500)
        val d = DeviceDescription.parse(desc(nas.replace("Living Room NAS", "  $long\t\n ")), location)!!
        assertEquals(80, d.friendlyName.length)
        val unnamed = DeviceDescription.parse(desc(nas.replace("<friendlyName>Living Room NAS</friendlyName>", "")), location)!!
        assertEquals("ExampleDLNA", unnamed.friendlyName)
        val noUdn = DeviceDescription.parse(desc(nas.replace(Regex("<UDN>.*</UDN>"), "")), location)!!
        assertEquals(location.toString(), noUdn.udn)
    }

    @Test
    fun entitiesAndDoctypesAreRefused() {
        val xxe = """<?xml version="1.0"?><!DOCTYPE root [<!ENTITY x SYSTEM "file:///etc/passwd">]><root><device><friendlyName>&x;</friendlyName></device></root>"""
        try {
            DeviceDescription.parse(xxe, location)
            fail("a DOCTYPE parsed")
        } catch (e: DlnaException) {
            assertTrue(e.message!!.contains("document type"))
        }
    }
}
