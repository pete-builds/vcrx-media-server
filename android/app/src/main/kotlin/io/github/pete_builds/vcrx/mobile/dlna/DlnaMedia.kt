package io.github.pete_builds.vcrx.mobile.dlna

import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.MediaItem
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.TransferListener
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.drm.DrmSessionManagerProvider
import androidx.media3.exoplayer.source.MediaSource
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.exoplayer.upstream.LoadErrorHandlingPolicy
import androidx.media3.extractor.DefaultExtractorsFactory
import java.io.IOException
import okhttp3.Call

/**
 * How a file from another media server reaches the player. Its address is
 * marked "dlna+http://..." on the media item. [DlnaMediaSourceFactory] plays
 * every marked item as one progressive file through [DlnaOnlyDataSource],
 * which opens marked LAN addresses through the DLNA client and nothing else.
 * No playlist format (HLS, DASH, SmoothStreaming) is ever used for one, so a
 * server cannot hand the player further addresses to fetch: a playlist that
 * gets this far is read as a file and fails. Everything unmarked goes to the
 * app's usual media source factory, unchanged.
 */
object DlnaUri {
    private const val PREFIX = "dlna+"

    /** Which way the player opens an item's address. */
    enum class Route { Normal, Dlna }

    /** [url] marked for the DLNA client, or null when it is not a LAN address or is a playlist ([isManifest]). */
    fun wrap(url: String, mimeType: String? = null): String? {
        if (isManifest(url, mimeType)) return null
        return LanHosts.allowedUrl(url)?.let { PREFIX + it }
    }

    /** The http address behind a marked one, or null when [s] is not marked. */
    fun unwrap(s: String): String? = if (s.startsWith("${PREFIX}http://", ignoreCase = true)) s.substring(PREFIX.length) else null

    /**
     * The address the DLNA client may open for marked [s]: still a LAN
     * address, and not a playlist. Null refuses it.
     */
    fun target(s: String): String? = unwrap(s)?.let { LanHosts.allowedUrl(it) }?.toString()?.takeUnless { isManifest(it, null) }

    fun isMarked(s: String): Boolean = s.startsWith(PREFIX, ignoreCase = true)

    /** A marked address always goes the DLNA way, valid or not (the DLNA source then refuses an invalid one). */
    fun route(uri: String): Route = if (isMarked(uri)) Route.Dlna else Route.Normal

    private val MANIFEST_TYPES = setOf(
        "application/x-mpegurl", "application/vnd.apple.mpegurl", "audio/mpegurl", "audio/x-mpegurl",
        "application/dash+xml", "application/vnd.ms-sstr+xml",
    )

    /**
     * Whether [url] or [mimeType] names a streaming playlist the player would
     * otherwise read as HLS, DASH or SmoothStreaming (by type, or by the path
     * patterns Media3 infers them from).
     */
    fun isManifest(url: String, mimeType: String?): Boolean {
        if (mimeType != null && mimeType.trim().lowercase().substringBefore(';').trim() in MANIFEST_TYPES) return true
        val path = url.substringBefore('#').lowercase()
        val bare = path.substringBefore('?')
        return bare.endsWith(".m3u8") || bare.endsWith(".m3u") || bare.endsWith(".mpd") ||
            Regex("\\.isml?(/manifest(\\(.*\\))?)?$").containsMatchIn(bare) ||
            "format=m3u8" in path || "format=mpd" in path
    }
}

/** Opens only [DlnaUri] marked LAN addresses, with [http]; anything else is refused, never passed on. */
@OptIn(UnstableApi::class)
class DlnaOnlyDataSource(private val http: DataSource) : DataSource {
    private var marked: Uri? = null
    private var opened = false

    override fun addTransferListener(transferListener: TransferListener) = http.addTransferListener(transferListener)

    override fun open(dataSpec: DataSpec): Long {
        val target = DlnaUri.target(dataSpec.uri.toString()) ?: throw IOException("Not a home network file")
        marked = dataSpec.uri
        opened = true
        return http.open(dataSpec.buildUpon().setUri(Uri.parse(target)).build())
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (!opened) throw IOException("Not open")
        return http.read(buffer, offset, length)
    }

    /** The marked address, so anything resolved against it stays marked and comes back here. */
    override fun getUri(): Uri? = marked

    override fun getResponseHeaders(): Map<String, List<String>> = if (opened) http.responseHeaders else emptyMap()

    override fun close() {
        marked = null
        if (opened) {
            opened = false
            http.close()
        }
    }

    class Factory(private val http: DataSource.Factory) : DataSource.Factory {
        override fun createDataSource(): DataSource = DlnaOnlyDataSource(http.createDataSource())
    }
}

/**
 * The player's media source factory: marked items ([DlnaUri.route]) as one
 * progressive file through [DlnaOnlyDataSource] on [dlnaHttp], everything
 * else through [normal].
 */
@OptIn(UnstableApi::class)
class DlnaMediaSourceFactory(
    private val normal: MediaSource.Factory,
    dlnaHttp: Call.Factory,
    extractors: DefaultExtractorsFactory = DefaultExtractorsFactory(),
) : MediaSource.Factory {
    /** Every marked item: one progressive file, through [DlnaOnlyDataSource] only. */
    internal val dlna: MediaSource.Factory = ProgressiveMediaSource.Factory(DlnaOnlyDataSource.Factory(OkHttpDataSource.Factory(dlnaHttp)), extractors)

    override fun setDrmSessionManagerProvider(drmSessionManagerProvider: DrmSessionManagerProvider): MediaSource.Factory = apply {
        normal.setDrmSessionManagerProvider(drmSessionManagerProvider)
        dlna.setDrmSessionManagerProvider(drmSessionManagerProvider)
    }

    override fun setLoadErrorHandlingPolicy(loadErrorHandlingPolicy: LoadErrorHandlingPolicy): MediaSource.Factory = apply {
        normal.setLoadErrorHandlingPolicy(loadErrorHandlingPolicy)
        dlna.setLoadErrorHandlingPolicy(loadErrorHandlingPolicy)
    }

    override fun getSupportedTypes(): IntArray = normal.supportedTypes

    /** The factory for an item's address: [dlna] for every marked one, valid or not, [normal] for the rest. */
    fun factoryFor(uri: String): MediaSource.Factory = when (DlnaUri.route(uri)) {
        DlnaUri.Route.Dlna -> dlna
        DlnaUri.Route.Normal -> normal
    }

    override fun createMediaSource(mediaItem: MediaItem): MediaSource =
        factoryFor(mediaItem.localConfiguration?.uri?.toString().orEmpty()).createMediaSource(mediaItem)
}
