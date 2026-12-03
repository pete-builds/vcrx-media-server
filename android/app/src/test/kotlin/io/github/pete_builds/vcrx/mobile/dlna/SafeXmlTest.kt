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
        // Nothing is skipped, so nothing can hide a declaration: not a processing
        // instruction holding "<!--" (which once fooled a comment-skipping check),
        // not a comment, not CDATA (a CDATA holding the words is refused too, by design).
        for (xml in listOf(
            "<?x <!-- ?><!DOCTYPE r [<!ENTITY a \"aaaa\"><!ENTITY b \"&a;&a;&a;\">]><!-- --><r>&b;</r>",
            "<!-- <!DOCTYPE r> --><r/>",
            "<r><![CDATA[<!ENTITY x>]]></r>",
            "<r><!dOcTyPe></r>",
        )) {
            try {
                SafeXml.parse(xml)
                fail("accepted: $xml")
            } catch (e: DlnaException) {
                assertTrue(e.message!!.contains("document type"))
            }
        }
        SafeXml.check("<!-- a comment --><x><![CDATA[a < b]]><?pi x?></x>")
    }

    @Test
    fun deepNestingAndTooManyElementsAreRefusedBeforeParsing() {
        // 300,000 nested elements once overflowed the stack in the DOM builder and textContent.
        val deep = "<DIDL-Lite>" + "<a>".repeat(300_000) + "</a>".repeat(300_000) + "</DIDL-Lite>"
        try {
            SafeXml.parse(deep)
            fail("deep XML parsed")
        } catch (e: DlnaException) {
            assertEquals("The device sent XML nested deeper than this app reads.", e.message)
        }
        val wide = "<r>" + "<a/>".repeat(SafeXml.MAX_ELEMENTS) + "</r>"
        try {
            SafeXml.parse(wide)
            fail("too many elements parsed")
        } catch (e: DlnaException) {
            assertEquals("The device sent more XML elements than this app reads.", e.message)
        }
        // At the limits it parses: empty elements do not nest, ">" in a quoted value is text.
        SafeXml.parse("<r>" + "<a/>".repeat(SafeXml.MAX_ELEMENTS - 1) + "</r>")
        SafeXml.parse("<a x=\"/>\">".repeat(SafeXml.MAX_DEPTH) + "</a>".repeat(SafeXml.MAX_DEPTH))
        try {
            SafeXml.checkShape("<a x='>'>".repeat(SafeXml.MAX_DEPTH + 1))
            fail("depth 65 accepted")
        } catch (_: DlnaException) {
        }
        // Comments, CDATA and processing instructions are not elements.
        SafeXml.checkShape("<r><!-- <a><a><a> --><![CDATA[<b><b>]]><?p <c><c>?></r>", maxDepth = 1, maxElements = 1)
    }

    @Test
    fun aByteOrderMarkAndNamespacesAreFine() {
        val root = SafeXml.parse("﻿<a:root xmlns:a=\"urn:x\"><a:child> hi </a:child></a:root>")
        assertEquals("root", root.local)
        assertEquals("hi", root.text("child"))
    }
}
