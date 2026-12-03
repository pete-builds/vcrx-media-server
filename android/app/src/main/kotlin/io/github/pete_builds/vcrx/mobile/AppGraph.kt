package io.github.pete_builds.vcrx.mobile

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import coil3.ImageLoader
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import coil3.request.crossfade
import io.github.pete_builds.vcrx.mobile.auto.Features
import io.github.pete_builds.vcrx.mobile.caps.CapabilityProbe
import io.github.pete_builds.vcrx.mobile.data.PhonePrefs
import io.github.pete_builds.vcrx.mobile.data.PlaybackEventSender
import io.github.pete_builds.vcrx.mobile.data.SessionGate
import io.github.pete_builds.vcrx.mobile.data.SettingsStore
import io.github.pete_builds.vcrx.mobile.data.TokenStore
import io.github.pete_builds.vcrx.mobile.dlna.DlnaClient
import io.github.pete_builds.vcrx.mobile.dlna.DlnaHome
import io.github.pete_builds.vcrx.mobile.dlna.HomeNetworkAccess
import io.github.pete_builds.vcrx.mobile.music.PodcastSubscribing
import io.github.pete_builds.vcrx.mobile.net.ApiException
import io.github.pete_builds.vcrx.mobile.net.ApiJson
import io.github.pete_builds.vcrx.mobile.net.AuthInterceptor
import io.github.pete_builds.vcrx.mobile.net.Capabilities
import io.github.pete_builds.vcrx.mobile.net.Library
import io.github.pete_builds.vcrx.mobile.net.ServerApi
import io.github.pete_builds.vcrx.mobile.net.User
import io.github.pete_builds.vcrx.mobile.net.podcastSubscribe
import io.github.pete_builds.vcrx.mobile.net.podcastUnsubscribe
import io.github.pete_builds.vcrx.mobile.offline.DownloadEligibility
import io.github.pete_builds.vcrx.mobile.offline.Downloads
import io.github.pete_builds.vcrx.mobile.offline.OfflineAudioStore
import io.github.pete_builds.vcrx.mobile.offline.OfflineStore
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import okhttp3.OkHttpClient

/** The app's singletons, built once by [VcrxApp]. No DI framework: there are few of them. */
class AppGraph(private val context: Context) {
    /** Outlives activities; for event delivery and syncs that must finish. */
    val appScope = CoroutineScope(SupervisorJob() + Dispatchers.Main)

    val settings = SettingsStore(context)
    val tokens = TokenStore(context)
    val prefs = PhonePrefs(context)

    /** One client for API calls, artwork, streams, subtitles and downloads, so all share the auth header. */
    val httpClient: OkHttpClient = OkHttpClient.Builder()
        .addInterceptor(
            AuthInterceptor(
                settings,
                tokens,
                "VCRX-Android/${BuildConfig.VERSION_NAME} (Android ${Build.VERSION.RELEASE}; ${Build.MANUFACTURER} ${Build.MODEL})",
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

    /** Icons and artwork from those servers: through [dlnaHttp], size capped, kept in memory only. */
    val dlnaImages: ImageLoader by lazy {
        val client = DlnaClient.imageClient(dlnaHttp)
        ImageLoader.Builder(context)
            .components { add(OkHttpNetworkFetcherFactory(callFactory = { client })) }
            .diskCache(null)
            .crossfade(true)
            .build()
    }

    private val gate = SessionGate()

    /** Moves on at every sign-in, profile switch and sign-out ([SessionGate]). */
    val sessionGeneration: StateFlow<Long> = gate.generation

    private val signedOutEvents = MutableSharedFlow<Unit>(extraBufferCapacity = 1)

    /** Emits when a request gets a 401; the UI returns to sign in. */
    val signedOut: SharedFlow<Unit> = signedOutEvents.asSharedFlow()

    val api: ServerApi = ServerApi(httpClient, { settings.serverUrl }, ApiJson, tokens::token) {
        tokens.clear()
        gate.bump()
        podcastSubscribing.reset()
        signedOutEvents.tryEmit(Unit)
    }

    /** Podcast subscribes and unsubscribes, run on the app's scope and kept for this session; see [PodcastSubscribing]. */
    val podcastSubscribing: PodcastSubscribing = PodcastSubscribing(
        appScope,
        askSubscribe = { feedUrl -> api.podcastSubscribe(feedUrl).id },
        askUnsubscribe = { podcastId -> api.podcastUnsubscribe(podcastId) },
    )

    val events = PlaybackEventSender(context, api, ApiJson, appScope)

    private val onlineState = MutableStateFlow(true)

    /** Whether the server answered the last time the app asked. Offline, the app opens to Downloads. */
    val online: StateFlow<Boolean> = onlineState.asStateFlow()

    private val meState = MutableStateFlow(prefs.cachedMe())

    /** Who this session is, kept on disk so an offline start still knows. */
    val me: StateFlow<User?> = meState.asStateFlow()

    private val kidState = MutableStateFlow<Boolean?>(null)

    /** Whether this session's profile is a kid's, from GET /profiles; null until the server has said (Home network stays hidden). */
    val profileKid: StateFlow<Boolean?> = kidState.asStateFlow()

    /** Home network (other DLNA servers) for this session: see [HomeNetworkAccess]. Hidden offline and while unknown. */
    fun homeNetworkAllowed(): Boolean = HomeNetworkAccess.allowed(
        known = online.value && me.value != null,
        invited = tokens.isInvitedDevice || me.value?.kind == "token",
        kid = kidState.value,
    )

    private val libraryState = MutableStateFlow(prefs.cachedLibraries())
    val libraries: StateFlow<List<Library>> = libraryState.asStateFlow()

    val offline = OfflineStore(context)

    /** Downloaded books and episodes, and the place in each, for playing and saving with no server. */
    val offlineAudio = OfflineAudioStore(context)

    val downloads: Downloads by lazy { Downloads(context, this) }

    /** What this phone decodes, probed once. The server picks direct play or a converted stream from it. */
    val capabilities: Capabilities by lazy { CapabilityProbe.probe(context) }

    fun canDownload(): Boolean = DownloadEligibility.allowed(me.value, tokens.isInvitedDevice)

    /**
     * What the server offers this session, for the navigation and Android Auto's
     * root: music and audiobook libraries from /libraries, podcasts from /me (never
     * on an invited device). An older server reports neither, so both stay hidden.
     */
    fun features(): Features = Features.of(libraries.value, me.value, tokens.isInvitedDevice)

    /**
     * Asks the server who this is. Unreachable marks the app offline; any answer
     * marks it online and, signed in, sends progress kept while offline.
     */
    suspend fun refresh(): Boolean {
        if (settings.serverUrl == null || tokens.token() == null) return false
        // Who this is and whether a kid are published together, and only while this is
        // still the session the refresh began in (a switch meanwhile makes it stale).
        val session = gate.current()
        return try {
            val user = api.me()
            val kid = runCatching { api.profiles() }.getOrNull()
                ?.let { r -> HomeNetworkAccess.kidOf(r.profiles.associate { it.id to it.kid }, r.currentId, user.id) }
            val current = gate.publish(session) {
                meState.value = user
                prefs.saveMe(user)
                onlineState.value = true
                kidState.value = kid
            }
            if (!current) return false
            runCatching { api.libraries() }.getOrNull()?.let {
                libraryState.value = it
                prefs.saveLibraries(it)
            }
            offline.sync(api, capabilities)
            offlineAudio.sync(api)
            true
        } catch (e: ApiException.Unreachable) {
            onlineState.value = false
            false
        } catch (e: ApiException) {
            onlineState.value = e !is ApiException.Unreachable
            false
        }
    }

    fun setSignedIn(user: User) {
        // A new session, maybe another person or server: nothing from the last one carries over.
        gate.bump()
        podcastSubscribing.reset()
        kidState.value = null
        meState.value = user
        prefs.saveMe(user)
        onlineState.value = true
        appScope.launch { refresh() }
    }

    fun forgetSession() {
        gate.bump()
        podcastSubscribing.reset()
        kidState.value = null
        meState.value = null
        prefs.saveMe(null)
    }

    /** Re-checks the server whenever the phone gets a network back, which also syncs offline progress. */
    fun watchNetwork() {
        val cm = context.getSystemService(ConnectivityManager::class.java) ?: return
        runCatching {
            cm.registerDefaultNetworkCallback(
                object : ConnectivityManager.NetworkCallback() {
                    override fun onAvailable(network: Network) {
                        appScope.launch { refresh() }
                    }

                    override fun onLost(network: Network) {
                        appScope.launch { refresh() }
                    }
                },
            )
        }
    }
}
