package io.github.pete_builds.vcrx.tv

import android.content.Context
import android.content.res.Resources
import android.os.Build
import coil3.ImageLoader
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import coil3.request.crossfade
import io.github.pete_builds.vcrx.tv.data.PlaybackEventSender
import io.github.pete_builds.vcrx.tv.data.PreferencesStore
import io.github.pete_builds.vcrx.tv.data.ProfilePrefs
import io.github.pete_builds.vcrx.tv.data.SettingsStore
import io.github.pete_builds.vcrx.tv.data.TokenStore
import io.github.pete_builds.vcrx.tv.dlna.DlnaClient
import io.github.pete_builds.vcrx.tv.dlna.DlnaHome
import io.github.pete_builds.vcrx.tv.music.AudiobookPlayer
import io.github.pete_builds.vcrx.tv.music.MusicPlayer
import io.github.pete_builds.vcrx.tv.net.AuthInterceptor
import io.github.pete_builds.vcrx.tv.net.ServerApi
import io.github.pete_builds.vcrx.tv.net.ApiJson
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import io.github.pete_builds.vcrx.tv.ui.rewind.RewindLogic
import io.github.pete_builds.vcrx.tv.ui.rewind.RewindState
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.serialization.json.Json
import okhttp3.OkHttpClient

/** The app's singletons, built once by [TvApplication]. No DI framework: there are few of them. */
class AppGraph(context: Context) {
    /** Outlives activities; used for event delivery and other work that must finish. */
    val appScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    /** For the few messages built outside Compose; Compose code uses stringResource. */
    val resources: Resources = context.resources

    val settings = SettingsStore(context)
    // Music outlives screens, not sessions: a sign-out, a 401, or a switch of
    // profile stops whatever the previous session was playing.
    val tokens = TokenStore(context).apply {
        onSessionChange = {
            MusicPlayer.stopIfRunning()
            AudiobookPlayer.stopIfRunning()
        }
    }
    val profilePrefs = ProfilePrefs(context)

    /** Settings and remembered subtitle choices, kept per server and user. */
    val preferences = PreferencesStore(context, settings)

    val json: Json = ApiJson

    /** One client for API calls, artwork, streams and subtitles, so all share the auth header and the pool. */
    val httpClient: OkHttpClient = OkHttpClient.Builder()
        .addInterceptor(
            AuthInterceptor(
                settings,
                tokens,
                "${context.getString(R.string.user_agent_product)}/${BuildConfig.VERSION_NAME} " +
                    "(Android ${Build.VERSION.RELEASE}; ${Build.MANUFACTURER} ${Build.MODEL})",
            ),
        )
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .build()

    /**
     * For media servers on the home network (DLNA): a client of its own, so
     * nothing of VCRX's (the sign-in, the app's User-Agent) reaches them, and
     * its address checks and limits apply to every request (see [DlnaClient]).
     */
    val dlnaHttp: OkHttpClient = DlnaClient.httpClient()

    /** The media servers found on the home network, VCRX itself left out. */
    val dlna = DlnaHome({ settings.serverUrl }, DlnaClient(dlnaHttp))

    private val appContext: Context = context.applicationContext

    /** Icons and artwork from those servers: through [dlnaHttp], size capped, kept in memory only. */
    val dlnaImages: ImageLoader by lazy {
        val client = DlnaClient.imageClient(dlnaHttp)
        ImageLoader.Builder(appContext)
            .components { add(OkHttpNetworkFetcherFactory(callFactory = { client })) }
            .diskCache(null)
            .crossfade(true)
            .build()
    }

    private val signedOutEvents = MutableSharedFlow<Unit>(extraBufferCapacity = 1)

    /** Emits when any request gets a 401; the UI returns to the Login screen. */
    val signedOut: SharedFlow<Unit> = signedOutEvents.asSharedFlow()

    private val rewindState = MutableStateFlow<RewindState?>(null)

    /**
     * Set when a lent tape's loan is over (401 loan_ended): the UI shows "Be kind,
     * rewind." instead of Login, and the player closes. Cleared by the next sign-in.
     */
    val rewind: StateFlow<RewindState?> = rewindState.asStateFlow()

    fun clearRewind() {
        rewindState.value = null
    }

    val api = ServerApi(httpClient, { settings.serverUrl }, json, tokens::token) { error ->
        tokens.clear()
        val rewound = RewindLogic.from(error)
        if (rewound != null) rewindState.value = rewound else signedOutEvents.tryEmit(Unit)
    }

    val playbackEvents = PlaybackEventSender(context, api, json, appScope)
}
