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
 * nothing with it but fail. Any DOCTYPE, ENTITY, ATTLIST, ELEMENT or
 * NOTATION declaration anywhere in the text, in any case, is refused before
 * the parser sees it, so no entity can be declared, expanded or fetched; the
 * rule skips nothing (not comments, not processing instructions, not CDATA),
 * so no wrapping can hide a declaration from it. The parser's own switches
 * differ between the JVM and Android, so the check does not rely on them;
 * they are set too where the platform has them. Nesting and the number of
 * elements are bounded before parsing too, since the DOM builder and
 * textContent recurse; a stack or memory failure while parsing becomes a
 * [DlnaException] rather than ending the app. The caller has already bounded
 * the size.
 */
object SafeXml {
    /** Deeper than any description, SOAP reply or DIDL-Lite listing. */
    const val MAX_DEPTH = 64

    /** A page of 100 rows has a few thousand elements. */
    const val MAX_ELEMENTS = 50_000

    private val DECLARATIONS = listOf("<!doctype", "<!entity", "<!attlist", "<!element", "<!notation")

    /** Refuses [xml] when it holds a markup declaration anywhere, upper or lower case. */
    fun check(xml: String) {
        val lower = xml.lowercase()
        if (DECLARATIONS.any { it in lower }) {
            throw DlnaException("The device sent XML with a document type declaration, which is not allowed.")
        }
    }

    /**
     * Refuses [xml] when its elements nest deeper than [maxDepth] or number
     * more than [maxElements]. A plain scan, no recursion: comments, CDATA and
     * processing instructions are stepped over, quoted attribute values may
     * hold ">", and an empty element ("/>") does not nest.
     */
    fun checkShape(xml: String, maxDepth: Int = MAX_DEPTH, maxElements: Int = MAX_ELEMENTS) {
        var depth = 0
        var elements = 0
        var i = 0
        val n = xml.length
        while (true) {
            i = xml.indexOf('<', i)
            if (i < 0 || i + 1 >= n) return
            val c = xml[i + 1]
            when {
                xml.startsWith("<!--", i) -> i = xml.indexOf("-->", i + 4).let { if (it < 0) n else it + 3 }
                xml.startsWith("<![CDATA[", i) -> i = xml.indexOf("]]>", i + 9).let { if (it < 0) n else it + 3 }
                c == '?' -> i = xml.indexOf("?>", i + 2).let { if (it < 0) n else it + 2 }
                c == '/' -> {
                    depth--
                    i = xml.indexOf('>', i + 2).let { if (it < 0) n else it + 1 }
                }
                else -> {
                    var j = i + 1
                    var quote = 0.toChar()
                    while (j < n) {
                        val ch = xml[j]
                        if (quote != 0.toChar()) {
                            if (ch == quote) quote = 0.toChar()
                        } else if (ch == '"' || ch == '\'') {
                            quote = ch
                        } else if (ch == '>') {
                            break
                        }
                        j++
                    }
                    if (++elements > maxElements) throw DlnaException("The device sent more XML elements than this app reads.")
                    if (j >= n || xml[j - 1] != '/') {
                        if (++depth > maxDepth) throw DlnaException("The device sent XML nested deeper than this app reads.")
                    }
                    i = j + 1
                }
            }
        }
    }

    /** The document element of [xml], after [check] and [checkShape]. A BOM is skipped. */
    fun parse(xml: String): Element {
        val text = xml.removePrefix("\uFEFF")
        check(text)
        checkShape(text)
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
        } catch (e: StackOverflowError) {
            throw DlnaException("The device sent XML this app cannot read.", e)
        } catch (e: OutOfMemoryError) {
            throw DlnaException("The device sent XML this app cannot read.", e)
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
