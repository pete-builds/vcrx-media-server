package io.github.pete_builds.vcrx.mobile.dlna

import java.io.IOException
import java.io.StringReader
import javax.xml.parsers.DocumentBuilderFactory
import org.w3c.dom.Element
import org.w3c.dom.Node
import org.xml.sax.EntityResolver
import org.xml.sax.ErrorHandler
import org.xml.sax.InputSource
import org.xml.sax.SAXParseException

/**
 * XML from other devices on the network, parsed so that a hostile one can do
 * nothing with it but fail. Any DOCTYPE or ENTITY declaration is refused
 * before the parser sees the text, so no entity can be declared, expanded or
 * fetched (the parser's own switches for that differ between the JVM and
 * Android, so the check does not rely on them; they are set too where the
 * platform has them). The caller has already bounded the size.
 */
object SafeXml {
    /**
     * Refuses [xml] when it holds markup declarations: anything starting
     * "<!" other than a comment or a CDATA section, in upper or lower case.
     * Comments and CDATA are skipped whole, so "<!" inside them is text.
     */
    fun check(xml: String) {
        var i = xml.indexOf("<!")
        while (i >= 0) {
            val end = when {
                xml.startsWith("<!--", i) -> xml.indexOf("-->", i + 4).let { if (it < 0) xml.length else it + 3 }
                xml.startsWith("<![CDATA[", i) -> xml.indexOf("]]>", i + 9).let { if (it < 0) xml.length else it + 3 }
                else -> throw DlnaException("The device sent XML with a document type declaration, which is not allowed.")
            }
            i = xml.indexOf("<!", end)
        }
    }

    /** The document element of [xml], after [check]. A BOM is skipped. */
    fun parse(xml: String): Element {
        val text = xml.removePrefix("\uFEFF")
        check(text)
        val f = DocumentBuilderFactory.newInstance()
        f.isNamespaceAware = true
        f.isValidating = false
        f.isExpandEntityReferences = false
        f.isCoalescing = true
        for ((feature, on) in FEATURES) runCatching { f.setFeature(feature, on) }
        runCatching { f.isXIncludeAware = false }
        val builder = try {
            f.newDocumentBuilder()
        } catch (e: Exception) {
            throw DlnaException("This device cannot read XML.", e)
        }
        builder.setEntityResolver(NO_ENTITIES)
        builder.setErrorHandler(QUIET)
        return try {
            builder.parse(InputSource(StringReader(text))).documentElement
                ?: throw DlnaException("The device sent an empty XML document.")
        } catch (e: DlnaException) {
            throw e
        } catch (e: Exception) {
            throw DlnaException("The device sent XML that does not parse.", e)
        }
    }

    private val FEATURES = listOf(
        "http://apache.org/xml/features/disallow-doctype-decl" to true,
        "http://xml.org/sax/features/external-general-entities" to false,
        "http://xml.org/sax/features/external-parameter-entities" to false,
        "http://apache.org/xml/features/nonvalidating/load-external-dtd" to false,
    )

    private val NO_ENTITIES = EntityResolver { _, _ -> throw DlnaException("External entities are not allowed.") }

    private val QUIET = object : ErrorHandler {
        override fun warning(e: SAXParseException) = Unit

        override fun error(e: SAXParseException) = throw e

        override fun fatalError(e: SAXParseException) = throw e
    }
}

/**
 * A failure talking to a DLNA device, with a message fit to show. An
 * IOException, so OkHttp and Media3 treat it as a network failure.
 */
class DlnaException(message: String, cause: Throwable? = null) : IOException(message, cause)

/** An element's name without its namespace prefix. */
internal val Node.local: String get() = localName ?: nodeName.substringAfter(':')

/** The direct child elements named [name] (any namespace). */
internal fun Element.children(name: String): List<Element> {
    val out = ArrayList<Element>()
    var n = firstChild
    while (n != null) {
        if (n is Element && n.local == name) out += n
        n = n.nextSibling
    }
    return out
}

/** Every direct child element. */
internal fun Element.elements(): List<Element> {
    val out = ArrayList<Element>()
    var n = firstChild
    while (n != null) {
        if (n is Element) out += n
        n = n.nextSibling
    }
    return out
}

internal fun Element.child(name: String): Element? = children(name).firstOrNull()

/** The trimmed text of the first child named [name], or null when it is missing or blank. */
internal fun Element.text(name: String): String? = child(name)?.textContent?.trim()?.takeIf { it.isNotEmpty() }

/** An attribute by its name without a prefix, or null when it is missing or blank. */
internal fun Element.attr(name: String): String? {
    val a = attributes ?: return null
    for (i in 0 until a.length) {
        val n = a.item(i)
        if (n.local == name) return n.nodeValue?.trim()?.takeIf { it.isNotEmpty() }
    }
    return null
}

/** Text from another device, made safe to show: control characters dropped, at most [max] characters. */
internal fun shown(s: String?, max: Int = 200): String? =
    s?.filter { !it.isISOControl() }?.trim()?.take(max)?.takeIf { it.isNotEmpty() }
