package io.github.pete_builds.vcrx.mobile.dlna

import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.io.InputStream
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.concurrent.thread

/** A request the fake server received. */
data class Seen(val method: String, val path: String, val headers: Map<String, String>, val body: String)

/** What the fake server sends back; [stall] holds the connection open without answering. */
class Answer(val code: Int = 200, val body: ByteArray = ByteArray(0), val headers: Map<String, String> = emptyMap(), val noLength: Boolean = false, val stall: Boolean = false) {
    constructor(code: Int, body: String, headers: Map<String, String> = emptyMap()) : this(code, body.toByteArray(), headers)
}

/**
 * A tiny HTTP server on 127.0.0.1 for the client tests: no dependency, one
 * request per connection, every request recorded. [handler] answers by path.
 */
class FakeHttp(private val handler: (Seen) -> Answer) : Closeable {
    private val server = ServerSocket(0, 50, InetAddress.getByName("127.0.0.1"))
    val port: Int get() = server.localPort
    val seen = CopyOnWriteArrayList<Seen>()
    private val open = CopyOnWriteArrayList<Socket>()

    init {
        thread(isDaemon = true, name = "fake-http") {
            while (!server.isClosed) {
                val s = runCatching { server.accept() }.getOrNull() ?: break
                open += s
                thread(isDaemon = true) { runCatching { serve(s) } }
            }
        }
    }

    fun url(path: String) = "http://127.0.0.1:$port$path"

    private fun serve(s: Socket) {
        s.use {
            val input = BufferedInputStream(s.getInputStream())
            val head = readHead(input) ?: return
            val lines = head.split("\r\n")
            val (method, path) = lines[0].split(" ").let { it[0] to it[1] }
            val headers = lines.drop(1).filter { ':' in it }.associate { it.substringBefore(':').trim().lowercase() to it.substringAfter(':').trim() }
            val length = headers["content-length"]?.toIntOrNull() ?: 0
            val body = ByteArray(length)
            var read = 0
            while (read < length) {
                val n = input.read(body, read, length - read)
                if (n < 0) break
                read += n
            }
            val req = Seen(method, path, headers, String(body, 0, read))
            seen += req
            val a = handler(req)
            if (a.stall) {
                Thread.sleep(10_000)
                return
            }
            val out = s.getOutputStream()
            val sb = StringBuilder("HTTP/1.1 ${a.code} X\r\nConnection: close\r\n")
            a.headers.forEach { (k, v) -> sb.append("$k: $v\r\n") }
            if (!a.noLength) sb.append("Content-Length: ${a.body.size}\r\n")
            sb.append("\r\n")
            out.write(sb.toString().toByteArray())
            out.write(a.body)
            out.flush()
        }
    }

    private fun readHead(input: InputStream): String? {
        val buf = ByteArrayOutputStream()
        var last4 = 0
        while (true) {
            val b = input.read()
            if (b < 0) return null
            buf.write(b)
            last4 = (last4 shl 8) or b
            if (last4 == 0x0d0a0d0a) return buf.toString(Charsets.ISO_8859_1.name()).trimEnd()
            if (buf.size() > 64 * 1024) return null
        }
    }

    override fun close() {
        server.close()
        open.forEach { runCatching { it.close() } }
    }
}

/** Answers M-SEARCH on 127.0.0.1 the way a media server would, recording what it was sent. */
class FakeSsdp(private val reply: (String) -> String?) : Closeable {
    private val socket = DatagramSocket(0, InetAddress.getByName("127.0.0.1"))
    val port: Int get() = socket.localPort
    val received = CopyOnWriteArrayList<String>()

    init {
        thread(isDaemon = true, name = "fake-ssdp") {
            val buf = ByteArray(4096)
            while (!socket.isClosed) {
                val p = DatagramPacket(buf, buf.size)
                runCatching { socket.receive(p) }.getOrNull() ?: break
                val text = String(p.data, 0, p.length, Charsets.US_ASCII)
                received += text
                val answer = reply(text) ?: continue
                val bytes = answer.toByteArray(Charsets.ISO_8859_1)
                runCatching { socket.send(DatagramPacket(bytes, bytes.size, p.socketAddress)) }
            }
        }
    }

    override fun close() = socket.close()
}
