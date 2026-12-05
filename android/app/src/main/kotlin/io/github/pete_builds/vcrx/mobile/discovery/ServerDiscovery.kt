package io.github.pete_builds.vcrx.mobile.discovery

import android.content.Context
import android.content.pm.PackageManager
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.os.ext.SdkExtensions
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext

/**
 * Finds VCRX servers on the home network with Android's NsdManager while a
 * screen shows them. Every callback lands on the main thread. Anything that
 * goes wrong (no Wi-Fi, no permission, NSD refusing) leaves the list as it
 * is, empty at first: typing an address always works. Services are resolved
 * one at a time, since NsdManager before Android 14 refuses a second resolve
 * while one is running ([ResolveQueue] keeps that order: a service lost while
 * it resolves is not listed, and a resolve that never calls back is given up
 * after [RESOLVE_TIMEOUT_MS]). Copied, unchanged but for the package, in the TV
 * app (tv/.../discovery) and the phone app (android/.../discovery).
 */
class ServerDiscovery(context: Context, private val onChange: (List<FoundServer>) -> Unit) {
    private val app = context.applicationContext
    private val nsd: NsdManager? = app.getSystemService(NsdManager::class.java)
    private val main = Handler(Looper.getMainLooper())
    private val queue = ResolveQueue<NsdServiceInfo>(MAX_PENDING) { it.serviceName }
    private var stopped = false
    private var timeout: Pair<Int, Runnable>? = null // the running resolve's token and its give-up
    private var servers = emptyList<FoundServer>()
    private var listener: NsdManager.DiscoveryListener? = null
    private var lock: WifiManager.MulticastLock? = null

    fun start() {
        val nsd = nsd ?: return
        if (needsMulticastLock()) {
            lock = runCatching {
                app.getSystemService(WifiManager::class.java)?.createMulticastLock("vcrx-discovery")?.apply {
                    setReferenceCounted(false)
                    acquire()
                }
            }.getOrNull()
        }
        val l = object : NsdManager.DiscoveryListener {
            override fun onDiscoveryStarted(serviceType: String) = Unit

            override fun onDiscoveryStopped(serviceType: String) = Unit

            override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {
                main.post { release() }
            }

            override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) = Unit

            override fun onServiceFound(info: NsdServiceInfo) {
                main.post {
                    if (stopped || !queue.offer(info)) return@post
                    resolveNext()
                }
            }

            override fun onServiceLost(info: NsdServiceInfo) {
                main.post {
                    if (stopped) return@post
                    queue.lost(info.serviceName)
                    publish(FoundServers.lost(servers, info.serviceName))
                }
            }
        }
        listener = l
        runCatching { nsd.discoverServices(FoundServers.SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, l) }
            .onFailure { listener = null; release() }
    }

    /** Stops discovery; nothing is reported after this. Safe to call twice. */
    fun stop() {
        stopped = true
        queue.stop()
        timeout?.let { main.removeCallbacks(it.second) }
        timeout = null
        listener?.let { l -> runCatching { nsd?.stopServiceDiscovery(l) } }
        listener = null
        release()
    }

    private fun release() {
        lock?.let { runCatching { it.release() } }
        lock = null
    }

    @Suppress("DEPRECATION") // resolveService is the one way that works from API 26 to 37
    private fun resolveNext() {
        val nsd = nsd ?: return
        if (stopped) return
        val ticket = queue.next(SystemClock.uptimeMillis()) ?: return
        val resolver = object : NsdManager.ResolveListener {
            override fun onResolveFailed(info: NsdServiceInfo, errorCode: Int) {
                main.post {
                    // Busy with an earlier resolve that timed out and could not be
                    // cancelled: try this service again shortly, not drop it.
                    if (errorCode == NsdManager.FAILURE_ALREADY_ACTIVE) refused(ticket.token) else finished(ticket.token, null)
                }
            }

            override fun onServiceResolved(info: NsdServiceInfo) {
                main.post { finished(ticket.token, info) }
            }
        }
        // NsdManager may never call back (a service that went away mid-resolve
        // on some versions): give up after a while and move on.
        val giveUp = Runnable {
            timeout = null
            if (queue.timedOut(ticket.token)) {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                    runCatching { nsd.stopServiceResolution(resolver) }
                }
                resolveNext()
            }
        }
        timeout = ticket.token to giveUp
        main.postDelayed(giveUp, RESOLVE_TIMEOUT_MS)
        runCatching { nsd.resolveService(ticket.item, resolver) }
            .onFailure { finished(ticket.token, null) }
    }

    private fun cancelTimeout(token: Int) {
        timeout?.let { (t, r) ->
            if (t == token) {
                main.removeCallbacks(r)
                timeout = null
            }
        }
    }

    /** NsdManager refused the resolve [token] started, still busy with another. Runs on the main thread. */
    private fun refused(token: Int) {
        cancelTimeout(token)
        val pause = queue.busy(token, SystemClock.uptimeMillis())
        when {
            pause != null -> main.postDelayed({ resolveNext() }, pause)
            !queue.resolving -> resolveNext()
        }
    }

    /** One resolve ended, with [info] when it succeeded. Runs on the main thread. */
    private fun finished(token: Int, info: NsdServiceInfo?) {
        cancelTimeout(token)
        if (!queue.finish(token)) {
            // Lost meanwhile, timed out (the queue has moved on) or stopped.
            if (!queue.resolving) resolveNext()
            return
        }
        if (info != null) {
            FoundServers.fromService(info.serviceName, hosts(info), info.port, info.attributes.orEmpty())
                ?.let { publish(FoundServers.add(servers, it)) }
        }
        resolveNext()
    }

    private fun publish(list: List<FoundServer>) {
        if (list == servers) return
        servers = list
        onChange(list)
    }

    companion object {
        /** Services waiting to be resolved; a network full of adverts cannot grow it without end. */
        private const val MAX_PENDING = 32

        /** How long a resolve may take before it is given up on. */
        const val RESOLVE_TIMEOUT_MS = 10_000L

        /** Android 17's runtime permission for the local network (apps targeting API 37). */
        const val LOCAL_NETWORK = "android.permission.ACCESS_LOCAL_NETWORK"

        @Suppress("DEPRECATION") // host is the only address before Android 14
        fun hosts(info: NsdServiceInfo): List<String> {
            val addrs = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) info.hostAddresses else listOfNotNull(info.host)
            return addrs.mapNotNull { it.hostAddress }
        }

        /**
         * Before the T extensions 7 update (Android 12 and older, and Android
         * 13 without it), Wi-Fi drops multicast unless an app holds a
         * multicast lock, and mDNS answers are multicast.
         */
        fun needsMulticastLock(): Boolean {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return true
            return SdkExtensions.getExtensionVersion(Build.VERSION_CODES.TIRAMISU) < 7
        }

        /** Whether this device asks before the app may reach the home network (Android 17 and newer). */
        fun needsPermission(context: Context): Boolean =
            Build.VERSION.SDK_INT >= 37 && context.checkSelfPermission(LOCAL_NETWORK) != PackageManager.PERMISSION_GRANTED
    }
}

/**
 * The VCRX servers on this network while the calling screen is shown, empty
 * until one is found. On Android 17 it first asks for the local network
 * permission, which reaching the server needs anyway; refused, the list stays
 * empty. Discovery stops when the screen goes.
 */
@Composable
fun rememberFoundServers(): List<FoundServer> {
    val context = LocalContext.current
    var servers by remember { mutableStateOf(emptyList<FoundServer>()) }
    var ready by remember { mutableStateOf(!ServerDiscovery.needsPermission(context)) }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ready = true }
    LaunchedEffect(Unit) {
        if (!ready) runCatching { ask.launch(ServerDiscovery.LOCAL_NETWORK) }.onFailure { ready = true }
    }
    if (ready) {
        DisposableEffect(Unit) {
            val discovery = ServerDiscovery(context) { servers = it }
            discovery.start()
            onDispose { discovery.stop() }
        }
    }
    return servers
}
