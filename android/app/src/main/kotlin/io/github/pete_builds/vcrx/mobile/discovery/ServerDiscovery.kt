package io.github.pete_builds.vcrx.mobile.discovery

import android.content.Context
import android.content.pm.PackageManager
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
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
 * while one is running. Copied, unchanged but for the package, in the TV
 * app (tv/.../discovery) and the phone app (android/.../discovery).
 */
class ServerDiscovery(context: Context, private val onChange: (List<FoundServer>) -> Unit) {
    private val app = context.applicationContext
    private val nsd: NsdManager? = app.getSystemService(NsdManager::class.java)
    private val main = Handler(Looper.getMainLooper())
    private val pending = ArrayDeque<NsdServiceInfo>()
    private var resolving = false
    private var stopped = false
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
                    if (stopped || pending.size >= MAX_PENDING) return@post
                    pending.addLast(info)
                    resolveNext()
                }
            }

            override fun onServiceLost(info: NsdServiceInfo) {
                main.post {
                    if (stopped) return@post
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
        pending.clear()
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
        if (resolving || stopped) return
        val next = pending.removeFirstOrNull() ?: return
        resolving = true
        val done = {
            resolving = false
            resolveNext()
        }
        runCatching {
            nsd.resolveService(next, object : NsdManager.ResolveListener {
                override fun onResolveFailed(info: NsdServiceInfo, errorCode: Int) {
                    main.post(done)
                }

                override fun onServiceResolved(info: NsdServiceInfo) {
                    main.post {
                        if (!stopped) {
                            FoundServers.fromService(info.serviceName, hosts(info), info.port, info.attributes.orEmpty())
                                ?.let { publish(FoundServers.add(servers, it)) }
                        }
                        done()
                    }
                }
            })
        }.onFailure { done() }
    }

    private fun publish(list: List<FoundServer>) {
        if (list == servers) return
        servers = list
        onChange(list)
    }

    companion object {
        /** Services waiting to be resolved; a network full of adverts cannot grow it without end. */
        private const val MAX_PENDING = 32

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
