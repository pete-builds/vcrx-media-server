package io.github.pete_builds.vcrx.mobile.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import coil3.compose.AsyncImage
import io.github.pete_builds.vcrx.mobile.R
import io.github.pete_builds.vcrx.mobile.dlna.BrowsePager
import io.github.pete_builds.vcrx.mobile.dlna.DlnaDevice
import io.github.pete_builds.vcrx.mobile.dlna.DlnaEntry
import io.github.pete_builds.vcrx.mobile.dlna.DlnaHome
import io.github.pete_builds.vcrx.mobile.dlna.DlnaKind
import io.github.pete_builds.vcrx.mobile.dlna.DlnaSearchState
import io.github.pete_builds.vcrx.mobile.graph
import io.github.pete_builds.vcrx.mobile.player.VideoPlayerActivity
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

// Home network: other DLNA media servers on the same network (a NAS, for
// example), browsed folder by folder and played straight from them, as on the
// TV. VCRX itself is left out when it is the server this phone is signed in to.

/** The media servers found on the network, with Search again. Searches on first open. */
@Composable
fun DlnaServersScreen(onServer: (DlnaDevice) -> Unit) {
    val home = LocalContext.current.graph.dlna
    val state by home.search.collectAsState()
    val scope = rememberCoroutineScope()
    LaunchedEffect(Unit) { if (state == DlnaSearchState.Idle) home.refresh() }
    val searching = state == DlnaSearchState.Searching
    Column(Modifier.fillMaxSize()) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Media servers on this network. Files play straight from them; nothing is saved to VCRX.",
                style = MaterialTheme.typography.bodySmall,
                color = Brand.Muted,
                modifier = Modifier.weight(1f),
            )
            QuietButton(if (searching) "Searching" else "Search again", enabled = !searching, onClick = { scope.launch { home.refresh() } })
        }
        when (val s = state) {
            DlnaSearchState.Idle, DlnaSearchState.Searching -> Centered { CircularProgressIndicator(color = Brand.Green) }
            is DlnaSearchState.Failed -> Message(s.message)
            is DlnaSearchState.Found -> if (s.servers.isEmpty()) {
                Message(NOTHING_FOUND)
            } else {
                LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
                    items(s.servers, key = { it.udn }) { d ->
                        Row(
                            Modifier.fillMaxWidth().clickable { onServer(d) }.padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp),
                        ) {
                            DlnaArt(d.iconUrl, R.drawable.ic_home_network, Modifier.size(40.dp))
                            Column(Modifier.weight(1f)) {
                                Text(d.friendlyName, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                val model = listOf(d.manufacturer, d.modelName).filter { it.isNotBlank() }.distinct().joinToString(" ")
                                if (model.isNotEmpty()) Text(model, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1)
                            }
                        }
                    }
                }
            }
        }
    }
}

private const val NOTHING_FOUND = "No media servers found. This phone must be on the same Wi-Fi network as the server, " +
    "and the server's DLNA or UPnP media sharing must be on."

/** One folder of a server, a page at a time, kept while a subfolder is open. */
class DlnaFolderModel(private val home: DlnaHome, val device: DlnaDevice?, private val objectId: String) : ViewModel() {
    private val pager = device?.let { d -> BrowsePager({ start, count -> home.client.browse(d, objectId, start, count) }) }
    var entries by mutableStateOf<List<DlnaEntry>>(emptyList())
        private set
    var loading by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
        private set
    var complete by mutableStateOf(pager == null)
        private set
    private var job: Job? = null

    init {
        loadMore()
    }

    fun loadMore() {
        val p = pager ?: return
        if (job?.isActive == true || p.complete) return
        error = null
        loading = true
        job = viewModelScope.launch {
            try {
                p.loadMore()
                entries = p.entries
            } catch (e: Exception) {
                if (e is kotlinx.coroutines.CancellationException) throw e
                error = e.message ?: "The server did not answer."
            } finally {
                complete = p.complete
                loading = false
            }
        }
    }
}

/**
 * A folder: subfolders open below it, a video plays full screen and a song
 * plays the folder's songs from there in the background player. More rows
 * load as the list nears its end.
 */
@Composable
fun DlnaFolderScreen(udn: String, objectId: String, title: String, remote: MusicRemote?, onFolder: (DlnaDevice, DlnaEntry.Folder) -> Unit, onPlaying: () -> Unit) {
    val context = LocalContext.current
    val home = context.graph.dlna
    val model = viewModel { DlnaFolderModel(home, home.server(udn), objectId) }
    val device = model.device ?: return Message("This server is no longer listed. Go back to Home network and search again.")
    val list = rememberLazyListState()
    val nearEnd by remember { derivedStateOf { (list.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0) >= list.layoutInfo.totalItemsCount - 10 } }
    LaunchedEffect(nearEnd, model.entries.size) { if (nearEnd) model.loadMore() }
    Column(Modifier.fillMaxSize()) {
        Text(title, style = MaterialTheme.typography.titleLarge, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp))
        Text(device.friendlyName, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, modifier = Modifier.padding(horizontal = 16.dp))
        when {
            model.entries.isEmpty() && model.loading -> Centered { CircularProgressIndicator(color = Brand.Green) }
            model.entries.isEmpty() && model.error != null -> Centered {
                Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(model.error.orEmpty(), color = Brand.Muted)
                    BrandButton("Try again", onClick = model::loadMore)
                }
            }
            model.entries.isEmpty() && model.complete -> Message("This folder is empty.")
            else -> LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = PaddingValues(bottom = 24.dp)) {
                items(model.entries, key = { it.key }) { e ->
                    when (e) {
                        is DlnaEntry.Folder -> EntryRow(e.title, e.childCount?.let { "$it items" }, R.drawable.ic_library, null) { onFolder(device, e) }
                        is DlnaEntry.Media -> {
                            val line = listOfNotNull(e.artist.ifBlank { null }, e.durationMs?.let { formatTime(it) }, if (e.playable) null else unplayable(e)).joinToString(" · ")
                            EntryRow(e.title, line.ifEmpty { null }, iconFor(e.kind), e.artUrl, enabled = e.playable && (e.kind != DlnaKind.Audio || remote != null)) {
                                if (e.kind == DlnaKind.Video) {
                                    VideoPlayerActivity.playDlna(context, e.url!!, e.mimeType, e.title)
                                } else {
                                    val songs = model.entries.filterIsInstance<DlnaEntry.Media>().filter { it.playable && it.kind == DlnaKind.Audio }
                                    remote?.playDlna(songs, songs.indexOf(e))
                                    onPlaying()
                                }
                            }
                        }
                    }
                }
                if (!model.complete) {
                    item(key = "more") {
                        Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) {
                            val err = model.error
                            if (err != null) QuietButton("$err Try again", onClick = model::loadMore) else CircularProgressIndicator(color = Brand.Green, modifier = Modifier.size(24.dp))
                        }
                    }
                }
            }
        }
    }
}

private fun iconFor(kind: DlnaKind): Int = when (kind) {
    DlnaKind.Video -> R.drawable.ic_play
    DlnaKind.Audio -> R.drawable.ic_music
    DlnaKind.Image, DlnaKind.Other -> R.drawable.ic_library
}

private fun unplayable(e: DlnaEntry.Media): String = when {
    e.kind == DlnaKind.Image -> "Pictures do not open here"
    e.url == null -> "Not playable from here"
    else -> "Not a video or song"
}

@Composable
private fun EntryRow(title: String, line: String?, icon: Int, art: String?, enabled: Boolean = true, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable(enabled = enabled, onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        DlnaArt(art, icon, Modifier.size(40.dp).clip(RoundedCornerShape(4.dp)))
        Column(Modifier.weight(1f)) {
            Text(title, maxLines = 2, overflow = TextOverflow.Ellipsis, color = if (enabled) MaterialTheme.colorScheme.onSurface else Brand.Muted)
            if (line != null) Text(line, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (enabled && icon == R.drawable.ic_play) Icon(Icons.Filled.PlayArrow, contentDescription = null, tint = Brand.Muted)
    }
}

/** A picture from a home network server, through the DLNA image loader (never the app's), or [fallback]. */
@Composable
private fun DlnaArt(url: String?, fallback: Int, modifier: Modifier) {
    val loader = LocalContext.current.graph.dlnaImages
    Box(modifier.background(Brand.SurfaceHigh), contentAlignment = Alignment.Center) {
        Icon(painterResource(fallback), contentDescription = null, tint = Brand.Muted, modifier = Modifier.size(22.dp))
        if (url != null) AsyncImage(model = url, imageLoader = loader, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
    }
}
