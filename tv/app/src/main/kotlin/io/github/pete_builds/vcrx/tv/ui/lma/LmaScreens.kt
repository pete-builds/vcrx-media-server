package io.github.pete_builds.vcrx.tv.ui.lma

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.viewModelScope
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import io.github.pete_builds.vcrx.tv.AppGraph
import io.github.pete_builds.vcrx.tv.graph
import io.github.pete_builds.vcrx.tv.music.LiveMusic
import io.github.pete_builds.vcrx.tv.music.MusicPlayer
import io.github.pete_builds.vcrx.tv.net.ApiException
import io.github.pete_builds.vcrx.tv.net.LmaArtist
import io.github.pete_builds.vcrx.tv.net.LmaArtistYears
import io.github.pete_builds.vcrx.tv.net.LmaHome
import io.github.pete_builds.vcrx.tv.net.LmaRecording
import io.github.pete_builds.vcrx.tv.net.LmaShow
import io.github.pete_builds.vcrx.tv.net.lmaArtist
import io.github.pete_builds.vcrx.tv.net.lmaArtists
import io.github.pete_builds.vcrx.tv.net.lmaHome
import io.github.pete_builds.vcrx.tv.net.lmaShow
import io.github.pete_builds.vcrx.tv.net.lmaShows
import io.github.pete_builds.vcrx.tv.ui.browse.BrowseFocus
import io.github.pete_builds.vcrx.tv.ui.browse.LIVE_MUSIC
import io.github.pete_builds.vcrx.tv.ui.browse.itemFocus
import io.github.pete_builds.vcrx.tv.ui.components.BrandButton
import io.github.pete_builds.vcrx.tv.ui.components.BrandRow
import io.github.pete_builds.vcrx.tv.ui.components.EmptyView
import io.github.pete_builds.vcrx.tv.ui.components.Label
import io.github.pete_builds.vcrx.tv.ui.components.LoadState
import io.github.pete_builds.vcrx.tv.ui.components.LoadStateContent
import io.github.pete_builds.vcrx.tv.ui.components.TvTextField
import io.github.pete_builds.vcrx.tv.ui.graphViewModel
import io.github.pete_builds.vcrx.tv.ui.music.LocalMusicNav
import io.github.pete_builds.vcrx.tv.ui.music.MusicCard
import io.github.pete_builds.vcrx.tv.ui.music.clock
import io.github.pete_builds.vcrx.tv.ui.theme.Accent
import io.github.pete_builds.vcrx.tv.ui.theme.Gray
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

// The Live Music Archive: archive.org's live recordings, searched by band,
// browsed by year, played through VCRX, as on the web (views/lma.js). The
// server fetches from archive.org when asked and stores nothing.

class LmaSearchViewModel(private val graph: AppGraph) : ViewModel() {
    var query by mutableStateOf("")
    var results by mutableStateOf<LoadState<List<LmaArtist>>?>(null)
        private set

    /** The words the results are for, so the empty message names what was searched and Retry repeats it. */
    var searched by mutableStateOf("")
        private set
    private var job: Job? = null

    /**
     * Searches when asked (the keyboard's search key or the button), never on
     * each keystroke: every search is a request to archive.org.
     */
    fun search() = submit(query.trim())

    /** The search that failed, again, whatever the field says now. */
    fun retry() = submit(searched)

    private fun submit(q: String) {
        job?.cancel()
        searched = q
        if (q.isEmpty()) {
            results = null
            return
        }
        job = viewModelScope.launch {
            results = LoadState.Loading
            results = try {
                LoadState.Ready(graph.api.lmaArtists(q))
            } catch (e: ApiException) {
                LoadState.Failed(e)
            }
        }
    }
}

class LmaHomeViewModel(private val graph: AppGraph) : ViewModel() {
    var state by mutableStateOf<LoadState<LmaHome>>(LoadState.Loading)
        private set

    // Above init, which starts the first load: declared after it, its
    // initializer would run later and drop the first load's handle.
    private var job: Job? = null

    init {
        load()
    }

    /**
     * [quiet] keeps the rows on screen while it asks again, and keeps them if
     * that fails: the refresh each time Live Music comes back into view. The
     * server keeps the page 15 minutes, so asking often costs archive.org nothing.
     */
    /**
     * One load at a time: a quiet refresh while one runs (the first visit's
     * load meets the resume refresh) is skipped, and Retry replaces it, so
     * no late answer can overwrite a newer one.
     */
    fun load(quiet: Boolean = false) {
        if (quiet && job?.isActive == true) return
        job?.cancel()
        if (!quiet) state = LoadState.Loading
        job = viewModelScope.launch {
            state = try {
                LoadState.Ready(graph.api.lmaHome())
            } catch (e: ApiException) {
                if (quiet && state is LoadState.Ready) state else LoadState.Failed(e)
            }
        }
    }
}

// Front page cards share Browse's focus memory too, under ids of their own;
// the row id tells apart one recording that is in two rows.
private fun uploadKey(id: String) = -((id.hashCode().toLong() and 0xffffffffL) + (4L shl 40))

private val CARD_WIDTH = 150.dp

/**
 * The front page under the search box, as on the web: the featured bands,
 * then rows of their recordings and of other bands trending this week. A
 * card opens the band or the recording; Up from the first row reaches search.
 */
@Composable
private fun LmaFrontPage(focus: BrowseFocus) {
    val vm = graphViewModel(key = "$LIVE_MUSIC:home") { LmaHomeViewModel(it) }
    val api = LocalContext.current.graph.api
    val nav = LocalMusicNav.current
    // Back from a band or a show, or into the section again: refresh in place.
    LifecycleResumeEffect(vm) {
        vm.load(quiet = true)
        onPauseOrDispose { }
    }
    LoadStateContent(vm.state, onRetry = { vm.load() }) { home ->
        val rows = remember(home) { LiveMusic.homeRows(home) }
        if (home.featured.isEmpty() && rows.isEmpty()) {
            EmptyView("Nothing on the front page", "archive.org answered with no recordings. Search for a band instead.")
            return@LoadStateContent
        }
        LazyColumn(contentPadding = PaddingValues(top = 8.dp, bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
            if (home.featured.isNotEmpty()) {
                item(key = "featured") {
                    FrontRow("Featured bands") {
                        items(home.featured, key = { it.id }) { a ->
                            MusicCard(
                                title = a.name,
                                subtitle = LiveMusic.recordingCount(a.shows),
                                imageUrl = a.imageUrl.takeIf { it.isNotBlank() }?.let(api::absoluteUrl),
                                round = true,
                                width = CARD_WIDTH,
                                onClick = {
                                    focus.restoreItemId = bandKey(a.id)
                                    focus.restoreRowId = "featured"
                                    nav.openLmaArtist(a.id)
                                },
                                focusModifier = itemFocus(focus, bandKey(a.id), first = false, rowId = "featured"),
                            )
                        }
                    }
                }
            }
            rows.forEach { row ->
                item(key = row.id) {
                    FrontRow(row.title) {
                        items(row.uploads, key = { it.id }) { u ->
                            MusicCard(
                                title = u.artist.ifBlank { u.id },
                                subtitle = LiveMusic.uploadLine(u),
                                detail = row.note(u),
                                imageUrl = u.imageUrl.takeIf { it.isNotBlank() }?.let(api::absoluteUrl),
                                width = CARD_WIDTH,
                                onClick = {
                                    focus.restoreItemId = uploadKey(u.id)
                                    focus.restoreRowId = row.id
                                    nav.openLmaShow(u.id)
                                },
                                focusModifier = itemFocus(focus, uploadKey(u.id), first = false, rowId = row.id),
                            )
                        }
                    }
                }
            }
        }
    }
}

/** One titled row of cards that scrolls sideways. */
@Composable
private fun FrontRow(title: String, content: androidx.compose.foundation.lazy.LazyListScope.() -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Label(title, style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(start = 24.dp))
        // focusRestorer, as Home's rows have: coming back into a row lands on the card left there.
        LazyRow(
            modifier = Modifier.focusRestorer(),
            contentPadding = PaddingValues(horizontal = 24.dp),
            horizontalArrangement = Arrangement.spacedBy(16.dp),
            content = content,
        )
    }
}

// Band rows share Browse's focus memory with the other sections, under ids
// that cannot clash with an item's, an album's, an artist's or a podcast's.
private fun bandKey(id: String) = -((id.hashCode().toLong() and 0xffffffffL) + (3L shl 40))

/** Live Music in the Browse rail: a band search, as the web's first page. */
@Composable
fun LmaSection(focus: BrowseFocus) {
    val vm = graphViewModel(key = LIVE_MUSIC) { LmaSearchViewModel(it) }
    val nav = LocalMusicNav.current
    val field = remember { FocusRequester() }
    Column(Modifier.padding(top = 24.dp)) {
        Label("Live Music Archive", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(start = 24.dp, top = 12.dp))
        Text(
            "Live recordings from archive.org, streamed. Nothing is downloaded or kept.",
            style = MaterialTheme.typography.bodySmall,
            color = Gray,
            modifier = Modifier.padding(start = 24.dp, top = 4.dp, bottom = 12.dp),
        )
        Row(Modifier.padding(horizontal = 24.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            TvTextField(
                value = vm.query,
                onValueChange = { vm.query = it },
                label = "Search for a band",
                imeAction = ImeAction.Search,
                onImeAction = vm::search,
                modifier = Modifier.width(480.dp).focusRequester(field),
            )
            BrandButton("Search", onClick = vm::search, primary = true)
        }
        val results = vm.results
        Box(Modifier.padding(top = 8.dp)) {
            if (results != null) {
                LoadStateContent(results, onRetry = vm::retry) { artists ->
                    if (artists.isEmpty()) {
                        EmptyView("No matches", "No band in the Live Music Archive matches \"${vm.searched}\".")
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(start = 24.dp, end = 24.dp, top = 8.dp, bottom = 48.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            items(artists, key = { it.id }) { a ->
                                BrandRow(
                                    onClick = {
                                        focus.restoreItemId = bandKey(a.id)
                                        nav.openLmaArtist(a.id)
                                    },
                                    modifier = Modifier.width(640.dp).then(itemFocus(focus, bandKey(a.id), first = false)),
                                ) {
                                    Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                                        Text(a.name, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                                        Text(LiveMusic.recordingCount(a.shows), style = MaterialTheme.typography.bodySmall, color = Gray)
                                    }
                                }
                            }
                        }
                    }
                }
            } else {
                LmaFrontPage(focus)
            }
        }
    }
    LaunchedEffect(Unit) {
        if (focus.toContent && focus.restoreItemId == null) {
            runCatching { field.requestFocus() }
            focus.toContent = false
        }
    }
}

/** A band's page: its years and the chosen year's recordings. */
data class LmaYearPage(val artist: LmaArtistYears, val year: Int?, val shows: LoadState<List<LmaRecording>>)

class LmaArtistViewModel(private val graph: AppGraph, private val artistId: String, wantedYear: Int) : ViewModel() {
    var state by mutableStateOf<LoadState<LmaYearPage>>(LoadState.Loading)
        private set

    /** The recording last opened, which takes focus again on the way back. */
    var lastShow by mutableStateOf<String?>(null)

    /** A year was just chosen with its chip: focus stays on the chips rather than jumping to the list. */
    var stayOnYears = false
    private var wanted: Int? = wantedYear.takeIf { it > 0 }
    private var job: Job? = null

    init {
        load()
    }

    fun load() {
        state = LoadState.Loading
        viewModelScope.launch {
            state = try {
                val artist = graph.api.lmaArtist(artistId)
                val year = LiveMusic.pickYear(artist, wanted)
                // No year to ask about: nothing to load, rather than a spinner that never ends.
                LoadState.Ready(LmaYearPage(artist, year, if (year == null) LoadState.Ready(emptyList()) else LoadState.Loading))
            } catch (e: ApiException) {
                LoadState.Failed(e)
            }
            (state as? LoadState.Ready)?.value?.year?.let(::pickYear)
        }
    }

    fun pickYear(year: Int) {
        val page = (state as? LoadState.Ready)?.value ?: return
        wanted = year
        state = LoadState.Ready(page.copy(year = year, shows = LoadState.Loading))
        job?.cancel()
        job = viewModelScope.launch {
            val shows = try {
                LoadState.Ready(graph.api.lmaShows(artistId, year))
            } catch (e: ApiException) {
                LoadState.Failed(e)
            }
            val now = (state as? LoadState.Ready)?.value ?: return@launch
            if (now.year == year) state = LoadState.Ready(now.copy(shows = shows))
        }
    }
}

@Composable
fun LmaArtistScreen(artistId: String, year: Int = 0) {
    val vm = graphViewModel(key = "lma:artist:$artistId") { LmaArtistViewModel(it, artistId, year) }
    val nav = LocalMusicNav.current
    val yearFocus = remember { FocusRequester() }
    val showFocus = remember { FocusRequester() }
    LoadStateContent(vm.state, onRetry = vm::load) { page ->
        val years = remember(page.artist) { LiveMusic.years(page.artist) }
        Column(Modifier.fillMaxSize().padding(start = 48.dp, top = 40.dp, end = 32.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Label("Live Music Archive", color = Accent)
            Text(page.artist.name, style = MaterialTheme.typography.headlineSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val chips = rememberLazyListState(initialFirstVisibleItemIndex = years.indexOf(page.year).coerceAtLeast(0))
            LazyRow(state = chips, horizontalArrangement = Arrangement.spacedBy(8.dp), contentPadding = PaddingValues(vertical = 8.dp)) {
                items(years, key = { it }) { y ->
                    BrandButton(
                        y.toString(),
                        onClick = {
                            if (y != page.year) {
                                vm.stayOnYears = true
                                vm.pickYear(y)
                            }
                        },
                        primary = y == page.year,
                        modifier = if (y == page.year) Modifier.focusRequester(yearFocus) else Modifier,
                    )
                }
            }
            LoadStateContent(page.shows, onRetry = { page.year?.let(vm::pickYear) }) { shows ->
                val nights = remember(shows) { LiveMusic.nights(shows) }
                if (nights.isEmpty()) {
                    if (page.year == null) {
                        EmptyView("No recordings", "archive.org lists no dated recordings for this band.")
                    } else {
                        EmptyView("No recordings in ${page.year}", "Choose another year.")
                    }
                    LaunchedEffect(page.year) { runCatching { yearFocus.requestFocus() } }
                    return@LoadStateContent
                }
                Text(
                    "${LiveMusic.recordingCount(shows.size)} in ${page.year}",
                    style = MaterialTheme.typography.bodySmall,
                    color = Gray,
                )
                val target = vm.lastShow?.takeIf { id -> shows.any { it.id == id } } ?: shows.first().id
                LazyColumn(contentPadding = PaddingValues(top = 8.dp, bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    nights.forEach { night ->
                        item(key = "night:${night.key}") {
                            Text(
                                LiveMusic.heading(night),
                                style = MaterialTheme.typography.titleSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.padding(top = 12.dp, bottom = 4.dp),
                            )
                        }
                        items(night.recordings, key = { it.id }) { r ->
                            BrandRow(
                                onClick = {
                                    vm.lastShow = r.id
                                    vm.stayOnYears = false
                                    nav.openLmaShow(r.id)
                                },
                                modifier = if (r.id == target) Modifier.focusRequester(showFocus) else Modifier,
                            ) {
                                Row(Modifier.fillMaxWidth().padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                                    Column(Modifier.weight(1f)) {
                                        Text(r.source.ifBlank { "Recording" }, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        LiveMusic.venueNote(night, r)?.let {
                                            Text(it, style = MaterialTheme.typography.bodySmall, color = Gray, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                    }
                                    LiveMusic.rating(r)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = Gray, modifier = Modifier.padding(start = 16.dp)) }
                                }
                            }
                        }
                    }
                }
                // The first recording on arrival, the one opened on the way back; not after a chip changed the year.
                LaunchedEffect(page.year, shows) { if (!vm.stayOnYears) runCatching { showFocus.requestFocus() } }
            }
        }
    }
}

class LmaShowViewModel(private val graph: AppGraph, private val showId: String) : ViewModel() {
    var state by mutableStateOf<LoadState<LmaShow>>(LoadState.Loading)
        private set

    init {
        load()
    }

    fun load() {
        state = LoadState.Loading
        viewModelScope.launch {
            state = try {
                LoadState.Ready(graph.api.lmaShow(showId))
            } catch (e: ApiException) {
                LoadState.Failed(e)
            }
        }
    }
}

/** One recording: the night and its source on the left, its tracks on the right. A track plays the show from there. */
@Composable
fun LmaShowScreen(showId: String) {
    val vm = graphViewModel(key = "lma:show:$showId") { LmaShowViewModel(it, showId) }
    val context = LocalContext.current
    val player = remember { MusicPlayer.get(context.graph, context) }
    val playing by player.state.collectAsState()
    val nav = LocalMusicNav.current
    val playAll = remember { FocusRequester() }
    LoadStateContent(vm.state, onRetry = vm::load) { show ->
        val tracks = show.tracks.filter { it.streamUrl.isNotEmpty() }
        Row(Modifier.fillMaxSize().padding(start = 48.dp, top = 40.dp, end = 32.dp), horizontalArrangement = Arrangement.spacedBy(40.dp)) {
            Column(Modifier.width(360.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Label("Live Music Archive", color = Accent)
                Text(show.artist, style = MaterialTheme.typography.headlineSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
                Text(LiveMusic.night(show.date, show.venue), style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                if (show.location.isNotBlank()) Text(show.location, style = MaterialTheme.typography.bodyMedium, color = Gray, maxLines = 1)
                if (show.source.isNotBlank()) {
                    Text(show.source, style = MaterialTheme.typography.bodySmall, color = Gray, maxLines = 4, overflow = TextOverflow.Ellipsis)
                }
                if (show.streamOnly) {
                    Text("The band allows this recording to be streamed, not downloaded.", style = MaterialTheme.typography.bodySmall, color = Gray)
                }
                Spacer(Modifier.height(8.dp))
                BrandButton(
                    "Play show",
                    onClick = {
                        player.playShow(show)
                        nav.openNowPlaying()
                    },
                    primary = true,
                    icon = Icons.Filled.PlayArrow,
                    enabled = tracks.isNotEmpty(),
                    modifier = Modifier.focusRequester(playAll),
                )
            }
            if (tracks.isEmpty()) {
                EmptyView("No tracks to stream", "archive.org lists no audio for this recording.")
            } else {
                LazyColumn(contentPadding = PaddingValues(bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    items(tracks, key = { it.n }) { t ->
                        val current = playing.liveShow == show.id && playing.current?.id == LiveMusic.trackId(t.n)
                        BrandRow(
                            onClick = {
                                player.playShow(show, t.n)
                                nav.openNowPlaying()
                            },
                            selected = current,
                        ) {
                            Row(Modifier.fillMaxWidth().padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                                Text(t.n.toString(), color = Gray, modifier = Modifier.width(40.dp))
                                Text(t.title.ifEmpty { "Track ${t.n}" }, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                                if (t.durationS > 0) Text(clock((t.durationS * 1000).toLong()), color = Gray, modifier = Modifier.padding(start = 16.dp))
                            }
                        }
                    }
                }
            }
        }
        LaunchedEffect(show.id) { runCatching { playAll.requestFocus() } }
    }
}
