package io.github.pete_builds.vcrx.mobile.dlna

import androidx.annotation.OptIn
import androidx.media3.common.MediaItem
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.drm.DrmSessionManagerProvider
import androidx.media3.exoplayer.source.MediaSource
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.exoplayer.upstream.LoadErrorHandlingPolicy
import okhttp3.OkHttpClient
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * The player's choice of media source factory. A marked (home network) item
 * must never reach the app's usual factory, which would read HLS or DASH and
 * open its addresses through VCRX's client; it gets the progressive one on
 * the DLNA-only source. The choice is [DlnaMediaSourceFactory.factoryFor],
 * which createMediaSource calls with the item's address.
 */
@OptIn(UnstableApi::class)
class DlnaMediaSourceFactoryTest {
    /** The app's usual factory: any use for a marked item fails the test. */
    private class Normal : MediaSource.Factory {
        override fun setDrmSessionManagerProvider(drmSessionManagerProvider: DrmSessionManagerProvider) = this

        override fun setLoadErrorHandlingPolicy(loadErrorHandlingPolicy: LoadErrorHandlingPolicy) = this

        override fun getSupportedTypes(): IntArray = intArrayOf()

        override fun createMediaSource(mediaItem: MediaItem): MediaSource = throw AssertionError("the usual factory was asked")
    }

    @Test
    fun markedItemsGetTheProgressiveDlnaFactoryAndNothingElse() {
        val normal = Normal()
        val f = DlnaMediaSourceFactory(normal, OkHttpClient())
        for (uri in listOf(
            "dlna+http://192.168.1.20:8200/MediaItems/2.mkv",
            // A playlist or a bad address that is marked still goes the DLNA way, where it is read as a file or refused.
            "dlna+http://192.168.1.66:8200/media/film.m3u8",
            "dlna+http://8.8.8.8/x.mp4",
            "DLNA+file:///sdcard/x",
        )) {
            val chosen = f.factoryFor(uri)
            assertNotSame(uri, normal, chosen)
            assertSame(uri, f.dlna, chosen)
            assertTrue(uri, chosen is ProgressiveMediaSource.Factory)
        }
        for (uri in listOf("http://192.168.1.20:3750/api/v1/versions/3/file", "http://offline.invalid/x", "")) {
            assertSame(uri, normal, f.factoryFor(uri))
        }
    }
}
