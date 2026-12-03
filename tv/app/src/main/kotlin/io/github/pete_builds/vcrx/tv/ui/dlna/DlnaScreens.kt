package io.github.pete_builds.vcrx.tv.ui.dlna

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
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
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.tv.material3.Icon
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import coil3.compose.AsyncImage
import io.github.pete_builds.vcrx.tv.AppGraph
import io.github.pete_builds.vcrx.tv.dlna.BrowsePager
import io.github.pete_builds.vcrx.tv.dlna.DlnaDevice
import io.github.pete_builds.vcrx.tv.dlna.DlnaEntry
import io.github.pete_builds.vcrx.tv.dlna.DlnaKind
import io.github.pete_builds.vcrx.tv.dlna.DlnaSearchState
import io.github.pete_builds.vcrx.tv.graph
import io.github.pete_builds.vcrx.tv.music.MusicPlayer
import io.github.pete_builds.vcrx.tv.player.PlayerActivity
import io.github.pete_builds.vcrx.tv.ui.browse.BrowseFocus
import io.github.pete_builds.vcrx.tv.ui.components.AppIcons
import io.github.pete_builds.vcrx.tv.ui.components.BrandButton
import io.github.pete_builds.vcrx.tv.ui.components.BrandRow
import io.github.pete_builds.vcrx.tv.ui.components.EmptyView
import io.github.pete_builds.vcrx.tv.ui.components.Label
import io.github.pete_builds.vcrx.tv.ui.components.LoadingView
import io.github.pete_builds.vcrx.tv.ui.graphViewModel
import io.github.pete_builds.vcrx.tv.ui.music.LocalMusicNav
import io.github.pete_builds.vcrx.tv.ui.music.clock
import io.github.pete_builds.vcrx.tv.ui.theme.Accent
import io.github.pete_builds.vcrx.tv.ui.theme.Gray
import io.github.pete_builds.vcrx.tv.ui.theme.Surfaces
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

// Home network: other DLNA media servers on the same network (a NAS, for
// example), browsed folder by folder with the D-pad and played straight from
// them, as on the phone. VCRX itself is left out when it is the server this
// TV is signed in to: its libraries are already in the rail.

private const val NOTHING_FOUND = "This TV must be on the same network as the server, and the server's DLNA or UPnP media sharing must be on."

/** Home network in the Browse rail: the media servers found, and Search again. Searches the first time it opens. */
@Composable
fun DlnaSection(focus: BrowseFocus) {
    val graph = LocalContext.current.graph
    val home = graph.dlna
    val state by home.search.collectAsState()
    val scope = rememberCoroutineScope()
    val nav = LocalMusicNav.current
    val first = remember { FocusRequester() }
    val again = remember { FocusRequester() }
    LaunchedEffect(Unit) { if (state == DlnaSearchState.Idle) home.refresh() }
    val searching = state == DlnaSearchState.Searching
    Column(Modifier.padding(top = 24.dp)) {
        Label("Home network", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(start = 24.dp, top = 12.dp))
        Text(
            "Media servers on this network. Files play straight from them; nothing is saved to VCRX.",
            style = MaterialTheme.typography.bodySmall,
            color = Gray,
            modifier = Modifier.padding(start = 24.dp, top = 4.dp, bottom = 12.dp),
        )
        BrandButton(
            if (searching) "Searching" else "Search again",
            onClick = { scope.launch { home.refresh() } },
            enabled = !searching,
            modifier = Modifier.padding(start = 24.dp).focusRequester(again),
        )
        Box(Modifier.padding(top = 12.dp)) {
            when (val s = state) {
                DlnaSearchState.Idle, DlnaSearchState.Searching -> LoadingView(message = "Searching the network")
                is DlnaSearchState.Failed -> EmptyView("The search could not run", s.message)
                is DlnaSearchState.Found -> if (s.servers.isEmpty()) {
                    EmptyView("No media servers found", NOTHING_FOUND)
                } else {
                    LazyColumn(contentPadding = PaddingValues(start = 24.dp, end = 24.dp, bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        items(s.servers, key = { it.udn }) { d ->
                            BrandRow(
                                onClick = { nav.openDlnaFolder(d.udn, ROOT, d.friendlyName) },
                                modifier = Modifier.width(640.dp).then(if (d == s.servers.first()) Modifier.focusRequester(first) else Modifier),
                            ) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                                    DlnaArt(graph, d.iconUrl, AppIcons.HomeNetwork, Modifier.size(36.dp))
                                    Column {
                                        Text(d.friendlyName, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        val model = listOf(d.manufacturer, d.modelName).filter { it.isNotBlank() }.distinct().joinToString(" ")
                                        if (model.isNotEmpty()) Text(model, style = MaterialTheme.typography.bodySmall, color = Gray, maxLines = 1)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    // The rail handed over: the first server, or Search again when there is none.
    LaunchedEffect(state, focus.toContent) {
        if (!focus.toContent || searching) return@LaunchedEffect
        val found = (state as? DlnaSearchState.Found)?.servers.orEmpty()
        runCatching { if (found.isNotEmpty()) first.requestFocus() else again.requestFocus() }
        focus.toContent = false
    }
}

private const val ROOT = "0"

/** One folder of a server, a page at a time, kept while a subfolder or the player is open. */
class DlnaFolderViewModel(graph: AppGraph, udn: String, private val objectId: String) : ViewModel() {
    val device: DlnaDevice? = graph.dlna.server(udn)
    private val pager = device?.let { d -> BrowsePager({ start, count -> graph.dlna.client.browse(d, objectId, start, count) }) }
    var entries by mutableStateOf<List<DlnaEntry>>(emptyList())
        private set
    var loading by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
        private set
    var complete by mutableStateOf(pager == null)
        private set

    /** The row last opened, which takes focus again on the way back. */
    var lastId by mutableStateOf<String?>(null)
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
 * A folder: a subfolder opens below it, a video plays full screen, and a
 * song plays the folder's songs from there in the music player. More rows
 * load as focus nears the end of the list.
 */
@Composable
fun DlnaFolderScreen(udn: String, objectId: String, title: String) {
    val context = LocalContext.current
    val graph = context.graph
    val vm = graphViewModel(key = "dlna:$udn:$objectId") { DlnaFolderViewModel(it, udn, objectId) }
    val nav = LocalMusicNav.current
    val device = vm.device
    val target = remember { FocusRequester() }
    val retry = remember { FocusRequester() }
    Column(Modifier.fillMaxSize().padding(start = 48.dp, top = 40.dp, end = 32.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Label("Home network", color = Accent)
        Text(title, style = MaterialTheme.typography.headlineSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (device == null) {
            EmptyView("This server is no longer listed", "Go back to Home network and search again.")
            return@Column
        }
        Text(device.friendlyName, style = MaterialTheme.typography.bodySmall, color = Gray)
        val list = rememberLazyListState()
        val nearEnd by remember { derivedStateOf { (list.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0) >= list.layoutInfo.totalItemsCount - 10 } }
        LaunchedEffect(nearEnd, vm.entries.size) { if (nearEnd) vm.loadMore() }
        when {
            vm.entries.isEmpty() && vm.loading -> LoadingView()
            vm.entries.isEmpty() && vm.error != null -> Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                EmptyView("This folder did not open", vm.error)
                BrandButton("Try again", onClick = vm::loadMore, primary = true, modifier = Modifier.focusRequester(retry))
                LaunchedEffect(Unit) { runCatching { retry.requestFocus() } }
            }
            vm.entries.isEmpty() && vm.complete -> EmptyView("This folder is empty")
            else -> {
                val focusId = vm.lastId?.takeIf { id -> vm.entries.any { it.id == id } } ?: vm.entries.first().id
                LazyColumn(state = list, contentPadding = PaddingValues(top = 8.dp, bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    items(vm.entries, key = { it.key }) { e ->
                        val modifier = Modifier.width(760.dp).then(if (e.id == focusId) Modifier.focusRequester(target) else Modifier)
                        when (e) {
                            is DlnaEntry.Folder -> EntryRow(graph, e.title, e.childCount?.let { "$it items" }, AppIcons.Movie, null, modifier) {
                                vm.lastId = e.id
                                nav.openDlnaFolder(udn, e.id, e.title)
                            }
                            is DlnaEntry.Media -> {
                                val line = listOfNotNull(e.artist.ifBlank { null }, e.durationMs?.let(::clock), if (e.playable) null else unplayable(e)).joinToString(" · ")
                                EntryRow(graph, e.title, line.ifEmpty { null }, iconFor(e.kind), e.artUrl, modifier, dim = !e.playable) {
                                    if (!e.playable) return@EntryRow
                                    vm.lastId = e.id
                                    if (e.kind == DlnaKind.Video) {
                                        context.startActivity(PlayerActivity.dlnaIntent(context, e.url!!, e.mimeType, e.title))
                                    } else {
                                        MusicPlayer.get(graph, context).playHomeNetwork(vm.entries, e)
                                        nav.openNowPlaying()
                                    }
                                }
                            }
                        }
                    }
                    if (!vm.complete) {
                        item(key = "more") {
                            val err = vm.error
                            if (err != null) {
                                BrandButton("Try again", onClick = vm::loadMore, modifier = Modifier.padding(top = 8.dp))
                            } else {
                                Text("Loading more", style = MaterialTheme.typography.bodySmall, color = Gray, modifier = Modifier.padding(8.dp))
                            }
                        }
                    }
                }
                // The first row on arrival, the one opened on the way back.
                LaunchedEffect(focusId) { runCatching { target.requestFocus() } }
            }
        }
    }
}

private fun iconFor(kind: DlnaKind): ImageVector = when (kind) {
    DlnaKind.Video -> AppIcons.Movie
    DlnaKind.Audio -> AppIcons.Audio
    DlnaKind.Image, DlnaKind.Other -> AppIcons.More
}

private fun unplayable(e: DlnaEntry.Media): String = when {
    e.kind == DlnaKind.Image -> "Pictures do not open here"
    e.url == null -> "Not playable from here"
    else -> "Not a video or song"
}

@Composable
private fun EntryRow(graph: AppGraph, title: String, line: String?, icon: ImageVector, art: String?, modifier: Modifier, dim: Boolean = false, onClick: () -> Unit) {
    BrandRow(onClick = onClick, modifier = modifier, restColor = if (dim) Gray else androidx.compose.ui.graphics.Color.White) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
            DlnaArt(graph, art, icon, Modifier.size(36.dp).clip(RoundedCornerShape(4.dp)))
            Column(Modifier.fillMaxWidth()) {
                Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (line != null) Text(line, style = MaterialTheme.typography.bodySmall, color = Gray, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

/** A picture from a home network server, through the DLNA image loader (never the app's), over [fallback]. */
@Composable
private fun DlnaArt(graph: AppGraph, url: String?, fallback: ImageVector, modifier: Modifier) {
    Box(modifier.background(Surfaces.Raised), contentAlignment = Alignment.Center) {
        Icon(fallback, contentDescription = null, tint = Gray, modifier = Modifier.size(20.dp))
        if (url != null) AsyncImage(model = url, imageLoader = graph.dlnaImages, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
    }
}
