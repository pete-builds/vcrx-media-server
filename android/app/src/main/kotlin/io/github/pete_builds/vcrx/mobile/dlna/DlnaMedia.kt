package io.github.pete_builds.vcrx.mobile.dlna

import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.TransferListener
import java.io.IOException

/**
 * How a file from another media server reaches the player. Its address is
 * marked "dlna+http://..." on the media item, and [DlnaRoutingDataSource]
 * opens marked addresses through the DLNA client (no VCRX sign-in or
 * headers, no redirects) after checking the address again; everything else
 * goes to the app's usual data source, unchanged.
 */
object DlnaUri {
    private const val PREFIX = "dlna+"

    /** [url] marked for the DLNA client, or null when it is not an address the app follows. */
    fun wrap(url: String): String? = LanHosts.allowedUrl(url)?.let { PREFIX + it }

    /** The http address behind a marked one, or null when [s] is not marked. */
    fun unwrap(s: String): String? = if (s.startsWith("${PREFIX}http://", ignoreCase = true)) s.substring(PREFIX.length) else null

    /**
     * Where a marked address may be opened: the http address when it is still
     * a LAN address ([LanHosts]), null to refuse. Unmarked addresses are not
     * this client's: [isMarked] says which.
     */
    fun target(s: String): String? = unwrap(s)?.let { LanHosts.allowedUrl(it)?.toString() }

    fun isMarked(s: String): Boolean = s.startsWith(PREFIX, ignoreCase = true)
}

/** Opens [DlnaUri] marked addresses with [dlna] and everything else with [normal]. */
@OptIn(UnstableApi::class)
class DlnaRoutingDataSource(private val normal: DataSource, private val dlna: DataSource) : DataSource {
    private var current: DataSource? = null

    override fun addTransferListener(transferListener: TransferListener) {
        normal.addTransferListener(transferListener)
        dlna.addTransferListener(transferListener)
    }

    override fun open(dataSpec: DataSpec): Long {
        val uri = dataSpec.uri.toString()
        if (!DlnaUri.isMarked(uri)) {
            current = normal
            return normal.open(dataSpec)
        }
        val target = DlnaUri.target(uri) ?: throw IOException("Not a home network address")
        current = dlna
        return dlna.open(dataSpec.buildUpon().setUri(Uri.parse(target)).build())
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int =
        current?.read(buffer, offset, length) ?: throw IOException("Not open")

    override fun getUri(): Uri? = current?.uri

    override fun getResponseHeaders(): Map<String, List<String>> = current?.responseHeaders ?: emptyMap()

    override fun close() {
        val c = current
        current = null
        c?.close()
    }

    /** Wraps two factories; the player's media source factory takes this one. */
    class Factory(private val normal: DataSource.Factory, private val dlna: DataSource.Factory) : DataSource.Factory {
        override fun createDataSource(): DataSource = DlnaRoutingDataSource(normal.createDataSource(), dlna.createDataSource())
    }
}
