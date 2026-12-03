package io.github.pete_builds.vcrx.mobile.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.pete_builds.vcrx.mobile.R
import io.github.pete_builds.vcrx.mobile.graph
import io.github.pete_builds.vcrx.mobile.music.Opml
import io.github.pete_builds.vcrx.mobile.music.PodcastCharts
import io.github.pete_builds.vcrx.mobile.music.PodcastPlayback
import io.github.pete_builds.vcrx.mobile.music.PodcastSubscribing
import io.github.pete_builds.vcrx.mobile.net.ApiException
import io.github.pete_builds.vcrx.mobile.net.PodcastCategories
import io.github.pete_builds.vcrx.mobile.net.PodcastCategory
import io.github.pete_builds.vcrx.mobile.net.PodcastChartShow
import io.github.pete_builds.vcrx.mobile.net.PodcastEpisode
import io.github.pete_builds.vcrx.mobile.net.PodcastSearchResult
import io.github.pete_builds.vcrx.mobile.net.episodeArtworkUrl
import io.github.pete_builds.vcrx.mobile.net.podcastArtworkUrl
import io.github.pete_builds.vcrx.mobile.net.podcastCategories
import io.github.pete_builds.vcrx.mobile.net.podcastChart
import io.github.pete_builds.vcrx.mobile.net.podcastContinue
import io.github.pete_builds.vcrx.mobile.net.podcastExportOpml
import io.github.pete_builds.vcrx.mobile.net.podcastImportOpml
import io.github.pete_builds.vcrx.mobile.net.podcastNewEpisodes
import io.github.pete_builds.vcrx.mobile.net.podcastRefresh
import io.github.pete_builds.vcrx.mobile.net.podcastSearch
import io.github.pete_builds.vcrx.mobile.net.podcastSetCategories
import io.github.pete_builds.vcrx.mobile.net.podcastSetPlayed
import io.github.pete_builds.vcrx.mobile.net.podcastShow
import io.github.pete_builds.vcrx.mobile.net.podcastSubscribe
import io.github.pete_builds.vcrx.mobile.net.podcasts
import io.github.pete_builds.vcrx.mobile.offline.DownloadEligibility
import io.github.pete_builds.vcrx.mobile.offline.DownloadKeys
import java.text.DateFormat
import java.util.Date
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** "Nov 3, 2026", in the phone's own format. */
private fun formatDate(ms: Long?): String? = ms?.let { DateFormat.getDateInstance(DateFormat.MEDIUM).format(Date(it)) }

/**
 * What the Podcasts screen's cards and search results need to offer Subscribe: the
 * session's subscribing ([PodcastSubscribing], held by AppGraph, so a rotation or a
 * trip away and back keeps what was started) and a way to start one.
 */
@Stable
private class Subscribing(val state: PodcastSubscribing.State, val start: (feedUrl: String, title: String) -> Unit)

/** Data loaded from the server, and the [PodcastSubscribing.State.revision] it was asked for at. */
private data class Loaded<T>(val at: Int, val value: T)

/**
 * Loads [load] for [owner], again whenever [key] changes, keeping the last answer on
 * screen while the next one loads, so the reload after a subscribe never flashes a
 * spinner. A reload that fails keeps the last answer; with none yet, it is the failure.
 * A new [owner] (another search) starts from nothing.
 */
@Composable
private fun <T> keptLoad(owner: Any?, key: Any?, load: suspend () -> T): Load<T> {
    val state = remember(owner) { mutableStateOf<Load<T>>(Load.Loading) }
    LaunchedEffect(owner, key) {
        state.value = try {
            Load.Ready(load())
        } catch (e: Exception) {
            if (e is kotlinx.coroutines.CancellationException) throw e
            state.value.takeIf { it is Load.Ready } ?: Load.Failed(e.message ?: "Something went wrong.")
        }
    }
    return state.value
}

/** The value of a loaded row, or nothing when it is loading, failed or empty: an empty row is not drawn. */
private fun <T> Load<List<T>>.rowOrNull(): List<T>? = if (this is Load.Ready) value.takeIf { it.isNotEmpty() } else null

/** How many new episodes the dashboard lists before "All new episodes". */
private const val NEW_PREVIEW = 5

/**
 * Podcasts: a search box on top when the server searches the podcast directory, then
 * Continue listening (episodes part way, each one tap from playing where it stopped),
 * New episodes, Your shows and (with search) a Popular row for each category this
 * person picked, which they are asked for the first time they open Podcasts. An empty
 * row is not drawn. Every row reloads when a subscribe or unsubscribe finishes.
 */
@Composable
fun PodcastsScreen(onShow: (Long) -> Unit, onAdd: () -> Unit, remote: MusicRemote?, onPlaying: () -> Unit) {
    val graph = LocalContext.current.graph
    val me by graph.me.collectAsState()
    val discover = PodcastCharts.offered(me)
    // Moves on for changes made on this screen (an import, an episode marked played).
    var reload by remember { mutableIntStateOf(0) }
    var query by rememberSaveable { mutableStateOf("") }
    // What was searched: a search goes to Apple through the server, so only on the keyboard's search key.
    var searched by rememberSaveable { mutableStateOf("") }
    val subscribing by graph.podcastSubscribing.state.collectAsState()
    val subs = remember(subscribing) { Subscribing(subscribing) { feedUrl, title -> graph.podcastSubscribing.start(feedUrl, title) } }
    // The screen's one copy of the person's categories, for the first-open picker and the Popular rows.
    var categories by remember { mutableStateOf(PodcastCharts.CategoryState()) }
    var picking by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    suspend fun loadCategories() {
        val startedAt = categories.revision
        categories = categories.startLoad()
        try {
            val answer = graph.api.podcastCategories()
            // Read the state again after the wait: a save may have landed meanwhile, and wins.
            categories = categories.loaded(startedAt, answer)
        } catch (e: Exception) {
            if (e is kotlinx.coroutines.CancellationException) throw e
            categories = categories.loadFailed(startedAt, e.message ?: "Something went wrong.")
        }
    }
    LaunchedEffect(discover) {
        if (discover) loadCategories()
    }
    val keyboard = LocalSoftwareKeyboardController.current
    val focus = LocalFocusManager.current
    Column(Modifier.fillMaxSize()) {
        if (discover) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                leadingIcon = { Icon(Icons.Filled.Search, null) },
                placeholder = { Text("Search podcasts") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = {
                    searched = query.trim()
                    keyboard?.hide()
                    focus.clearFocus()
                }),
                modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 8.dp),
            )
        }
        if (discover && searched.isNotEmpty()) {
            QuietButton("Back to podcasts", onClick = {
                searched = ""
                query = ""
            }, modifier = Modifier.padding(horizontal = 8.dp))
            SearchResults(searched, subs, onShow)
            return@Column
        }
        val rev = subs.state.revision
        val continuing = keptLoad("continue", rev to reload) { graph.api.podcastContinue() }
        val news = keptLoad("new", rev to reload) { graph.api.podcastNewEpisodes() }
        val shows = keptLoad("shows", rev to reload) { graph.api.podcasts() }
        var allNew by rememberSaveable { mutableStateOf(false) }
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
            item(key = "tools") {
                Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Spacer(Modifier.weight(1f))
                    IconButton(onClick = onAdd) { Icon(Icons.Filled.Add, "Add a podcast") }
                    OpmlMenu(onImported = { reload++ })
                }
            }
            val failed = listOf(continuing, news, shows).firstNotNullOfOrNull { it as? Load.Failed }
            when {
                listOf(continuing, news, shows).all { it == Load.Loading } ->
                    item(key = "loading") { Box(Modifier.fillMaxWidth().height(160.dp), contentAlignment = Alignment.Center) { CircularProgressIndicator(color = Brand.Green) } }
                failed != null -> item(key = "failed") {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(failed.message, color = Brand.Muted, style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
                        QuietButton("Try again", onClick = { reload++ })
                    }
                }
            }
            continuing.rowOrNull()?.let { list ->
                item(key = "continue") {
                    Column(Modifier.padding(top = 8.dp)) {
                        Text("Continue listening", style = SectionTitle, modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp))
                        LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            items(list, key = { it.id }) { e -> ContinueCard(e, remote, onPlaying) }
                        }
                    }
                }
            }
            news.rowOrNull()?.let { list ->
                item(key = "new-title") { Text("New episodes", style = SectionTitle, modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 2.dp)) }
                val shown = if (allNew) list else list.take(NEW_PREVIEW)
                items(shown, key = { "new${it.id}" }) { e -> EpisodeRow(e, remote, onPlaying, withShow = true, onChanged = { reload++ }) }
                if (list.size > NEW_PREVIEW) {
                    item(key = "new-more") {
                        QuietButton(if (allNew) "Fewer" else "All ${list.size} new episodes", onClick = { allNew = !allNew }, modifier = Modifier.padding(horizontal = 8.dp))
                    }
                }
            }
            shows.rowOrNull()?.let { list ->
                item(key = "shows") {
                    Column(Modifier.padding(top = 12.dp)) {
                        Text("Your shows", style = SectionTitle, modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp))
                        LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            items(list, key = { it.id }) { p -> ShowCard(p, onShow) }
                        }
                    }
                }
            }
            if (shows is Load.Ready && shows.value.isEmpty()) {
                item(key = "none") {
                    Text(
                        if (discover) "No podcasts yet. Search above, pick from Popular, or tap + to add one by its feed's address." else "No podcasts yet. Tap + to add one by its feed's address.",
                        color = Brand.Muted,
                        modifier = Modifier.padding(16.dp),
                    )
                }
            }
            if (discover) popularRows(categories, subs, onShow, onChoose = { picking = true }, onRetry = { scope.launch { loadCategories() } })
        }
    }
    val c = categories.value
    if (c != null && (picking || PodcastCharts.shouldAsk(c))) {
        CategoryPicker(
            c,
            onSaved = {
                // A save always wins: a load that started before it is ignored when it answers.
                categories = categories.saved(it)
                picking = false
            },
            onDismiss = { picking = false },
        )
    }
}

/** A show the person subscribes to: its artwork, title and how many episodes are new. */
@Composable
private fun ShowCard(p: io.github.pete_builds.vcrx.mobile.net.Podcast, onShow: (Long) -> Unit) {
    val graph = LocalContext.current.graph
    Column(Modifier.width(130.dp).clickable { onShow(p.id) }) {
        Art(if (p.hasArtwork) graph.api.podcastArtworkUrl(p.id) else null, Modifier.fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(6.dp)))
        Text(p.title, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 6.dp))
        val line = when {
            p.newCount > 0 -> "${p.newCount} new"
            p.unplayedCount > 0 -> "${p.unplayedCount} unplayed"
            else -> p.author
        }
        Text(line, style = MaterialTheme.typography.bodySmall, color = if (p.newCount > 0) Brand.Green else Brand.Muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/** An episode part way through: tap to play from where it stopped. */
@Composable
private fun ContinueCard(e: PodcastEpisode, remote: MusicRemote?, onPlaying: () -> Unit) {
    val graph = LocalContext.current.graph
    Column(
        Modifier.width(150.dp).clickable(enabled = remote != null) {
            remote?.playEpisode(e.id)
            onPlaying()
        },
    ) {
        Box {
            Art(graph.api.episodeArtworkUrl(e.id), Modifier.fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(6.dp)))
            PodcastPlayback.progress(e)?.let { done ->
                LinearProgressIndicator(
                    progress = { done },
                    color = Brand.Green,
                    trackColor = Brand.Black,
                    modifier = Modifier.align(Alignment.BottomCenter).fillMaxWidth().height(3.dp),
                )
            }
        }
        Text(e.title, style = MaterialTheme.typography.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 6.dp))
        val line = listOfNotNull(e.podcastTitle.takeIf { it.isNotEmpty() }, PodcastPlayback.remaining(e)).joinToString(" · ")
        Text(line, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/**
 * Search results from the podcast directory, each marked by the server when the person
 * subscribes to it. A search runs only on the search key (or Try again), never because
 * a subscribe finished: each one sends the person's words to Apple, and a reload would
 * reorder the list under their finger. Subscribes and unsubscribes since the search
 * show through the tracker's marks.
 */
@Composable
private fun SearchResults(searched: String, subs: Subscribing, onShow: (Long) -> Unit) {
    val graph = LocalContext.current.graph
    // The revision the search was asked at, read when it starts.
    val rev = subs.state.revision
    var attempt by remember(searched) { mutableIntStateOf(0) }
    val results = keptLoad(searched, attempt) { Loaded(rev, PodcastCharts.eachFeedOnce(graph.api.podcastSearch(searched)) { it.feedUrl }) }
    when (results) {
        Load.Loading -> Centered { CircularProgressIndicator(color = Brand.Green) }
        is Load.Failed -> Centered {
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(results.message, color = Brand.Muted)
                BrandButton("Try again", onClick = { attempt++ })
            }
        }
        is Load.Ready -> {
            val found = results.value
            if (found.value.isEmpty()) return Message("No shows found for \"$searched\".")
            LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                items(found.value, key = { it.feedUrl }) { r -> SearchResultRow(r, found.at, subs, onShow) }
            }
        }
    }
}

/**
 * The Popular rows: a row of the chart for each category this person picked, in the
 * order they picked them, and a way to change the categories. The categories are the
 * screen's: Try again shows only after its load failed.
 */
private fun LazyListScope.popularRows(
    categories: PodcastCharts.CategoryState,
    subs: Subscribing,
    onShow: (Long) -> Unit,
    onChoose: () -> Unit,
    onRetry: () -> Unit,
) {
    item(key = "popular") {
        Text("Popular", style = SectionTitle, modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp))
    }
    val value = categories.value
    if (value == null) {
        item(key = "popular-state") {
            val failed = categories.failed
            Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                if (failed != null && !categories.loading) {
                    Text(failed, color = Brand.Muted, style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
                    QuietButton("Try again", onClick = onRetry)
                } else {
                    CircularProgressIndicator(color = Brand.Green, modifier = Modifier.size(24.dp))
                }
            }
        }
        return
    }
    val rows = PodcastCharts.pickedRows(value)
    item(key = "choose") {
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
                if (rows.isEmpty()) "Pick the kinds of shows you like to see what is popular in each." else "From Apple's podcast charts.",
                color = Brand.Muted,
                style = MaterialTheme.typography.bodySmall,
                modifier = Modifier.weight(1f),
            )
            QuietButton(if (rows.isEmpty()) "Choose categories" else "Categories", onClick = onChoose)
        }
    }
    items(rows, key = { "chart${it.id}" }) { category -> ChartRow(category, subs, onShow) }
}

/**
 * One category's Popular row. It loads on its own, so one slow chart does not hold up
 * the others, again whenever a subscribe or unsubscribe finishes, and is not drawn
 * when the chart is empty.
 */
@Composable
private fun ChartRow(category: PodcastCategory, subs: Subscribing, onShow: (Long) -> Unit) {
    val graph = LocalContext.current.graph
    val rev = subs.state.revision
    var attempt by remember { mutableIntStateOf(0) }
    val state = keptLoad(category.id, rev to attempt) { Loaded(rev, PodcastCharts.eachFeedOnce(graph.api.podcastChart(category.id).shows) { it.feedUrl }) }
    if (state is Load.Ready && state.value.value.isEmpty()) return
    Column(Modifier.padding(top = 12.dp)) {
        Text(PodcastCharts.rowTitle(category), style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp))
        when (state) {
            Load.Loading -> Box(Modifier.fillMaxWidth().height(120.dp), contentAlignment = Alignment.Center) { CircularProgressIndicator(color = Brand.Green) }
            is Load.Failed -> Row(Modifier.padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(state.message, color = Brand.Muted, style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
                QuietButton("Try again", onClick = { attempt++ })
            }
            is Load.Ready -> LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                items(state.value.value, key = { it.feedUrl }) { show -> ChartCard(show, state.value.at, subs, onShow) }
            }
        }
    }
}

/**
 * A chart show: its letter tile, title and author, and Subscribe, which turns into
 * Subscribed and opens the show. [loadedAt] is the revision its row was loaded at.
 */
@Composable
private fun ChartCard(show: PodcastChartShow, loadedAt: Int, subs: Subscribing, onShow: (Long) -> Unit) {
    val id = subs.state.subscribedId(show.feedUrl, PodcastCharts.serverId(show.subscribed, show.podcastId), loadedAt)
    val busy = subs.state.busy(show.feedUrl)
    Column(Modifier.width(140.dp).clickable(enabled = id != null) { id?.let(onShow) }) {
        Box(Modifier.fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(6.dp)).background(Brand.SurfaceHigh), contentAlignment = Alignment.Center) {
            Text(PodcastCharts.initial(show.title), style = MaterialTheme.typography.headlineLarge, color = Brand.Muted)
        }
        Text(show.title, style = MaterialTheme.typography.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 6.dp))
        val note = PodcastCharts.note(show)
        if (note.isNotEmpty()) Text(note, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (id != null) {
            Row(Modifier.padding(top = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                Icon(Icons.Filled.Check, null, tint = Brand.Green, modifier = Modifier.size(16.dp))
                Text("Subscribed", color = Brand.Green, style = MaterialTheme.typography.labelLarge)
            }
        } else {
            BrandButton(if (busy) "Adding" else "Subscribe", enabled = !busy, onClick = { subs.start(show.feedUrl, show.title) }, modifier = Modifier.padding(top = 6.dp))
        }
        subs.state.errors[show.feedUrl]?.let { Text(it, color = Brand.Error, style = MaterialTheme.typography.bodySmall, maxLines = 4, overflow = TextOverflow.Ellipsis) }
    }
}

/**
 * Pick categories: Apple's top-level podcast genres, as chips. On first open Skip saves
 * a choice of none, so the question is asked once; Categories on the Popular tab
 * brings it back.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CategoryPicker(categories: PodcastCategories, onSaved: (PodcastCategories) -> Unit, onDismiss: () -> Unit) {
    val graph = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var picked by remember(categories) { mutableStateOf(categories.picked) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val first = !categories.chosen
    fun save(ids: List<Int>) {
        busy = true
        error = null
        scope.launch {
            try {
                onSaved(graph.api.podcastSetCategories(ids))
            } catch (e: ApiException) {
                error = e.message
            } finally {
                busy = false
            }
        }
    }
    AlertDialog(
        // On first open a tap outside is a Skip, so the question is not asked on every visit.
        onDismissRequest = { if (!busy) { if (first) save(emptyList()) else onDismiss() } },
        title = { Text("What do you like to listen to?") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text("Pick categories to see their popular podcasts. You can change them later from Popular.", color = Brand.Muted, style = MaterialTheme.typography.bodySmall)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    categories.categories.forEach { c ->
                        FilterChip(
                            selected = c.id in picked,
                            onClick = { picked = PodcastCharts.toggle(picked, c.id) },
                            label = { Text(c.name) },
                            colors = FilterChipDefaults.filterChipColors(selectedContainerColor = Brand.Tint),
                        )
                    }
                }
                error?.let { Text(it, color = Brand.Error) }
            }
        },
        confirmButton = { BrandButton(if (busy) "Saving" else "Save", enabled = !busy, onClick = { save(picked) }) },
        dismissButton = { QuietButton(if (first) "Skip" else "Cancel", enabled = !busy, onClick = { if (first) save(emptyList()) else onDismiss() }) },
    )
}

/**
 * A show the directory search found: its name, author, genre and Subscribe, then
 * Subscribed, which opens it. [loadedAt] is the revision the results were loaded at.
 */
@Composable
private fun SearchResultRow(r: PodcastSearchResult, loadedAt: Int, subs: Subscribing, onShow: (Long) -> Unit) {
    // An older server sends no subscribed flag: it cannot say, so a show subscribed here stays Subscribed.
    val id = subs.state.subscribedId(r.feedUrl, PodcastCharts.serverId(r.subscribed, r.podcastId), loadedAt, serverKnows = r.subscribed != null)
    val busy = subs.state.busy(r.feedUrl)
    Column {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Column(Modifier.weight(1f)) {
                Text(r.title, maxLines = 2, overflow = TextOverflow.Ellipsis)
                FactLine(listOf(r.author, r.genre, "Explicit".takeIf { r.explicit }))
            }
            if (id != null) {
                QuietButton("Subscribed", onClick = { onShow(id) })
            } else {
                QuietButton(if (busy) "Adding" else "Subscribe", enabled = !busy, onClick = { subs.start(r.feedUrl, r.title) })
            }
        }
        subs.state.errors[r.feedUrl]?.let { Text(it, color = Brand.Error, style = MaterialTheme.typography.bodySmall) }
    }
}

/**
 * Import and Export OPML: move subscriptions from or to another podcast app.
 * Import picks a file with the system picker and sends it as it is; Export
 * saves the server's OPML where the listener chooses. Accounts only.
 */
@Composable
private fun OpmlMenu(onImported: () -> Unit) {
    val context = LocalContext.current
    val graph = context.graph
    val me by graph.me.collectAsState()
    if (!Opml.allowed(me, graph.tokens.isInvitedDevice)) return
    val scope = rememberCoroutineScope()
    var menu by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var outcome by remember { mutableStateOf<Pair<String, List<String>>?>(null) }
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        uri ?: return@rememberLauncherForActivityResult
        busy = true
        scope.launch {
            outcome = try {
                val file = withContext(Dispatchers.IO) { context.contentResolver.openInputStream(uri)?.use(Opml::read) } ?: ByteArray(0)
                val problem = Opml.check(file)
                if (problem != null) {
                    problem to emptyList()
                } else {
                    val r = graph.api.podcastImportOpml(file)
                    onImported()
                    Opml.summary(r) to r.failed.map { "${it.url}: ${it.reason}" }
                }
            } catch (e: ApiException) {
                (e.message ?: "The import failed.") to emptyList()
            } catch (e: java.io.IOException) {
                "Cannot read that file: ${e.message}" to emptyList()
            } finally {
                busy = false
            }
        }
    }
    val save = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument(Opml.MEDIA_TYPE)) { uri ->
        uri ?: return@rememberLauncherForActivityResult
        busy = true
        scope.launch {
            outcome = try {
                val file = graph.api.podcastExportOpml()
                withContext(Dispatchers.IO) { context.contentResolver.openOutputStream(uri)?.use { it.write(file) } }
                "Saved your podcasts as OPML." to emptyList()
            } catch (e: ApiException) {
                (e.message ?: "The export failed.") to emptyList()
            } catch (e: java.io.IOException) {
                "Cannot save there: ${e.message}" to emptyList()
            } finally {
                busy = false
            }
        }
    }
    Box {
        IconButton(onClick = { menu = true }, enabled = !busy) { Icon(Icons.Filled.MoreVert, "Import or export podcasts") }
        DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            DropdownMenuItem(text = { Text("Import OPML") }, onClick = {
                menu = false
                pick.launch(Opml.PICKER_TYPES)
            })
            DropdownMenuItem(text = { Text("Export OPML") }, onClick = {
                menu = false
                save.launch(Opml.EXPORT_NAME)
            })
        }
    }
    outcome?.let { (summary, failed) ->
        AlertDialog(
            onDismissRequest = { outcome = null },
            title = { Text("Podcasts") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(summary)
                    failed.take(20).forEach { Text(it, color = Brand.Muted, style = MaterialTheme.typography.bodySmall) }
                    if (failed.size > 20) Text("And ${failed.size - 20} more.", color = Brand.Muted, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = { QuietButton("OK", onClick = { outcome = null }) },
        )
    }
}

/** A show: its artwork and what it is, Refresh and Unsubscribe, and its episodes, newest first. */
@Composable
fun ShowScreen(podcastId: Long, remote: MusicRemote?, onPlaying: () -> Unit, onGone: () -> Unit) {
    val graph = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var reload by remember { mutableIntStateOf(0) }
    var confirm by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val subscribing by graph.podcastSubscribing.state.collectAsState()
    val leaving = podcastId in subscribing.leaving
    // A page rebuilt (the phone turned) while its unsubscribe runs follows that one out.
    LaunchedEffect(podcastId) {
        if (graph.podcastSubscribing.running(podcastId)?.await()?.isSuccess == true) onGone()
    }
    Loadable(podcastId to reload, { graph.api.podcastShow(podcastId) }) { show ->
        val p = show.podcast
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
            item {
                Column(Modifier.fillMaxWidth().padding(16.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Art(if (p.hasArtwork) graph.api.podcastArtworkUrl(p.id) else null, Modifier.widthIn(max = 260.dp).fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(8.dp)))
                    Text(p.title, style = MaterialTheme.typography.headlineSmall)
                    if (p.author.isNotEmpty()) Text(p.author, color = Brand.Green)
                    FactLine(listOf("${show.total} episodes", "${p.unplayedCount} unplayed".takeIf { p.unplayedCount > 0 }, "Explicit".takeIf { p.explicit }))
                    p.lastError?.let { Text("The last refresh failed: $it", color = Brand.Error, style = MaterialTheme.typography.bodySmall) }
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        QuietButton("Refresh", onClick = {
                            scope.launch {
                                try {
                                    graph.api.podcastRefresh(p.id)
                                    reload++
                                } catch (e: ApiException) {
                                    error = e.message
                                }
                            }
                        })
                        QuietButton(if (leaving) "Unsubscribing" else "Unsubscribe", enabled = !leaving, onClick = { confirm = true })
                    }
                    error?.let { Text(it, color = Brand.Error) }
                    if (p.description.isNotBlank()) {
                        var open by remember { mutableStateOf(false) }
                        Text(
                            p.description,
                            color = Brand.Muted,
                            style = MaterialTheme.typography.bodyMedium,
                            maxLines = if (open) Int.MAX_VALUE else 4,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.clickable { open = !open },
                        )
                    }
                }
            }
            if (show.episodes.isEmpty()) item { Text("The feed lists no episodes yet.", color = Brand.Muted, modifier = Modifier.padding(16.dp)) }
            items(show.episodes, key = { it.id }) { e -> EpisodeRow(e, remote, onPlaying, withShow = false, onChanged = { reload++ }) }
        }
        if (confirm) {
            AlertDialog(
                onDismissRequest = { confirm = false },
                title = { Text("Unsubscribe?") },
                text = { Text("${p.title} leaves your podcasts, with your place in its episodes.") },
                confirmButton = {
                    BrandButton("Unsubscribe", onClick = {
                        confirm = false
                        // The unsubscribe runs on the app's scope: Back or a rotation now
                        // leaves it to finish, and the Podcasts screen reloads when it does.
                        scope.launch {
                            graph.podcastSubscribing.unsubscribe(p.id, p.feedUrl)
                                .onSuccess { onGone() }
                                .onFailure { error = it.message ?: "Could not unsubscribe." }
                        }
                    })
                },
                dismissButton = { QuietButton("Cancel", onClick = { confirm = false }) },
            )
        }
    }
}

/** One episode: tap to play from its place; the menu marks it played or keeps it on the phone. */
@Composable
fun EpisodeRow(e: PodcastEpisode, remote: MusicRemote?, onPlaying: () -> Unit, withShow: Boolean, onChanged: () -> Unit) {
    val graph = LocalContext.current.graph
    val me by graph.me.collectAsState()
    val downloads by graph.downloads.entries.collectAsState()
    val scope = rememberCoroutineScope()
    var menu by remember { mutableStateOf(false) }
    val download = downloads.firstOrNull { it.id == DownloadKeys.episode(e.id) }
    Row(
        Modifier.fillMaxWidth().clickable(enabled = remote != null) {
            remote?.playEpisode(e.id)
            onPlaying()
        }.padding(start = 16.dp, top = 8.dp, bottom = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Art(graph.api.episodeArtworkUrl(e.id), Modifier.size(56.dp).clip(RoundedCornerShape(4.dp)))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            if (withShow && e.podcastTitle.isNotEmpty()) Text(e.podcastTitle, color = Brand.Muted, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(e.title, maxLines = 2, overflow = TextOverflow.Ellipsis, color = if (e.played) Brand.Muted else androidx.compose.ui.graphics.Color.White)
            val line = listOfNotNull("New".takeIf { e.new }, formatDate(e.publishedAt), PodcastPlayback.remaining(e)).joinToString(" · ")
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (download?.done == true) Icon(painterResource(R.drawable.ic_download), "Downloaded", tint = Brand.Green, modifier = Modifier.size(14.dp))
                Text(line, color = if (e.new) Brand.Green else Brand.Muted, style = MaterialTheme.typography.bodySmall)
            }
        }
        Box {
            IconButton(onClick = { menu = true }) { Icon(Icons.Filled.MoreVert, "More for this episode") }
            DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                DropdownMenuItem(
                    text = { Text(if (e.played) "Mark unplayed" else "Mark played") },
                    onClick = {
                        menu = false
                        scope.launch {
                            runCatching { graph.api.podcastSetPlayed(e.id, !e.played) }
                            onChanged()
                        }
                    },
                )
                if (DownloadEligibility.canDownloadEpisode(e.streamUrl, me, graph.tokens.isInvitedDevice)) {
                    when {
                        download == null -> DropdownMenuItem(text = { Text("Download") }, onClick = {
                            menu = false
                            graph.downloads.addEpisode(e)
                        })
                        else -> DropdownMenuItem(text = { Text(if (download.done) "Remove download" else "Cancel download") }, onClick = {
                            menu = false
                            graph.downloads.removeEpisode(e.id)
                        })
                    }
                }
            }
        }
    }
}

/**
 * Add a podcast: paste the feed's address, or, when the server searches a
 * podcast directory, search by name. The server fetches the feed before it
 * answers, so a bad address says why right here.
 */
@Composable
fun AddPodcastScreen(onAdded: (Long) -> Unit) {
    val graph = LocalContext.current.graph
    val me by graph.me.collectAsState()
    val scope = rememberCoroutineScope()
    var url by rememberSaveable { mutableStateOf("") }
    var query by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var results by remember { mutableStateOf<List<PodcastSearchResult>?>(null) }
    fun subscribe(feed: String) {
        if (busy || feed.isBlank()) return
        busy = true
        error = null
        scope.launch {
            try {
                onAdded(graph.api.podcastSubscribe(feed.trim()).id)
            } catch (e: ApiException) {
                error = e.message
            } finally {
                busy = false
            }
        }
    }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item {
            Text("The show's RSS feed address, from its website or another podcast app.", color = Brand.Muted)
        }
        item {
            OutlinedTextField(url, { url = it }, label = { Text("Feed address") }, placeholder = { Text("https://example.com/feed.xml") }, singleLine = true, modifier = Modifier.fillMaxWidth())
        }
        item { BrandButton(if (busy) "Adding" else "Subscribe", enabled = !busy && url.isNotBlank(), onClick = { subscribe(url) }) }
        error?.let { item { Text(it, color = Brand.Error) } }
        if (me?.podcastSearch == true) {
            item { RowHeader("Or search") }
            item {
                OutlinedTextField(
                    query,
                    { query = it },
                    leadingIcon = { Icon(Icons.Filled.Search, null) },
                    placeholder = { Text("A show's name") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            item {
                QuietButton("Search", enabled = query.isNotBlank() && !busy, onClick = {
                    scope.launch {
                        try {
                            results = graph.api.podcastSearch(query.trim())
                            error = null
                        } catch (e: ApiException) {
                            error = e.message
                        }
                    }
                })
            }
            results?.let { list ->
                if (list.isEmpty()) item { Text("No shows found.", color = Brand.Muted) }
                items(list, key = { it.feedUrl }) { r ->
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Column(Modifier.weight(1f)) {
                            Text(r.title, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            FactLine(listOf(r.author, r.genre, "Explicit".takeIf { r.explicit }))
                        }
                        QuietButton("Subscribe", enabled = !busy, onClick = { subscribe(r.feedUrl) })
                    }
                }
            }
        }
    }
}
