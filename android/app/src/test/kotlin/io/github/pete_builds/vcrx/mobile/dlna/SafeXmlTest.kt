package io.github.pete_builds.vcrx.mobile.dlna

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class SafeXmlTest {
    @Test
    fun declarationsAreRefusedByTheAppItselfNotOnlyByTheParser() {
        // check() runs before any parser, so the rule holds on Android, whose parser has other switches.
        for (xml in listOf(
            "<!DOCTYPE x><x/>",
            "<?xml version=\"1.0\"?>\n<!doctype x [<!ENTITY a \"b\">]><x>&a;</x>",
            "<x><!ENTITY y SYSTEM \"http://192.168.1.20/\"></x>",
            "<x><!ATTLIST x a CDATA #IMPLIED></x>",
            "<!-- fine --><!NOTATION n SYSTEM \"x\"><x/>",
        )) {
            try {
                SafeXml.check(xml)
                fail("accepted: $xml")
            } catch (e: DlnaException) {
                assertTrue(e.message!!.contains("document type"))
            }
        }
        SafeXml.check("<!-- a comment --><x><![CDATA[<!DOCTYPE inside CDATA is text>]]></x>")
    }

    @Test
    fun aByteOrderMarkAndNamespacesAreFine() {
        val root = SafeXml.parse("﻿<a:root xmlns:a=\"urn:x\"><a:child> hi </a:child></a:root>")
        assertEquals("root", root.local)
        assertEquals("hi", root.text("child"))
    }
}
