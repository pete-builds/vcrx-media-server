package io.github.pete_builds.vcrx.mobile.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.pete_builds.vcrx.mobile.graph
import io.github.pete_builds.vcrx.mobile.music.LiveMusic
import io.github.pete_builds.vcrx.mobile.net.LmaUpload
import io.github.pete_builds.vcrx.mobile.net.lmaArtist
import io.github.pete_builds.vcrx.mobile.net.lmaArtists
import io.github.pete_builds.vcrx.mobile.net.lmaHome
import io.github.pete_builds.vcrx.mobile.net.lmaShow
import io.github.pete_builds.vcrx.mobile.net.lmaShows

// The Live Music Archive on the phone, as on the web and the TV: a front page
// under a band search, a band's years and nights, and a recording that plays
// through VCRX in the background player. Not offered in Android Auto.

/** Live Music: the band search, and the front page until something is searched. */
@Composable
fun LmaHomeScreen(onArtist: (String) -> Unit, onShow: (String) -> Unit) {
    val api = LocalContext.current.graph.api
    var query by rememberSaveable { mutableStateOf("") }
    // What was searched: a search goes to archive.org, so only on the keyboard's search key.
    var searched by rememberSaveable { mutableStateOf("") }
    val keyboard = LocalSoftwareKeyboardController.current
    val focus = LocalFocusManager.current
    Column(Modifier.fillMaxSize()) {
        OutlinedTextField(
            value = query,
            onValueChange = { query = it },
            label = { Text("Search for a band") },
            singleLine = true,
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            // Put the keyboard away on search, so it never covers the results.
            keyboardActions = KeyboardActions(onSearch = {
                searched = query.trim()
                keyboard?.hide()
                focus.clearFocus()
            }),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
        )
        if (searched.isNotEmpty()) {
            QuietButton("Back to the front page", onClick = {
                searched = ""
                query = ""
            }, modifier = Modifier.padding(horizontal = 8.dp))
            Loadable("lma-search:$searched", { api.lmaArtists(searched) }) { artists ->
                if (artists.isEmpty()) return@Loadable Message("No band in the Live Music Archive matches \"$searched\".")
                LazyColumn(Modifier.fillMaxSize()) {
                    items(artists, key = { it.id }) { a ->
                        Row(
                            Modifier.fillMaxWidth().clickable { onArtist(a.id) }.padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(a.name, style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
                            Text(LiveMusic.recordingCount(a.shows), color = Brand.Muted, style = MaterialTheme.typography.bodySmall)
                        }
                    }
                }
            }
        } else {
            Loadable("lma-home", { api.lmaHome() }) { home ->
                val rows = LiveMusic.homeRows(home)
                if (home.featured.isEmpty() && rows.isEmpty()) return@Loadable Message("Nothing on the front page. Search for a band instead.")
                LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
                    if (home.featured.isNotEmpty()) {
                        item(key = "featured") {
                            FrontRow("Featured bands") {
                                items(home.featured, key = { it.id }) { a ->
                                    Column(Modifier.width(104.dp).clickable { onArtist(a.id) }, horizontalAlignment = Alignment.CenterHorizontally) {
                                        Art(a.imageUrl.takeIf { it.isNotBlank() }?.let(api::absoluteUrl), Modifier.fillMaxWidth().aspectRatio(1f).clip(CircleShape))
                                        Text(a.name, style = MaterialTheme.typography.bodySmall, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 6.dp))
                                    }
                                }
                            }
                        }
                    }
                    rows.forEach { row ->
                        item(key = row.id) {
                            FrontRow(row.title) {
                                items(row.uploads, key = { it.id }) { u -> UploadCard(u, row.note(u)) { onShow(u.id) } }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun FrontRow(title: String, content: androidx.compose.foundation.lazy.LazyListScope.() -> Unit) {
    Column(Modifier.padding(top = 12.dp)) {
        Text(title, style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp))
        LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), content = content)
    }
}

@Composable
private fun UploadCard(u: LmaUpload, note: String, onClick: () -> Unit) {
    val api = LocalContext.current.graph.api
    Column(Modifier.width(140.dp).clickable(onClick = onClick)) {
        Art(u.imageUrl.takeIf { it.isNotBlank() }?.let(api::absoluteUrl), Modifier.fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(6.dp)))
        Text(u.artist.ifBlank { u.id }, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 6.dp))
        Text(LiveMusic.night(u.date, u.venue), style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text(note, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1)
    }
}

/** A band: its years, newest first, and the chosen year's recordings by night. */
@Composable
fun LmaArtistScreen(artistId: String, onShow: (String) -> Unit, wantedYear: Int = 0) {
    val api = LocalContext.current.graph.api
    Loadable("lma-artist:$artistId", { api.lmaArtist(artistId) }) { artist ->
        val years = LiveMusic.years(artist)
        // The year asked for (a recording's, from its page) when the band has it, else its latest.
        var year by rememberSaveable(artistId) { mutableIntStateOf(LiveMusic.pickYear(artist, wantedYear.takeIf { it > 0 }) ?: 0) }
        Column(Modifier.fillMaxSize()) {
            Text(artist.name, style = MaterialTheme.typography.headlineSmall, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp))
            LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                items(years, key = { it }) { y ->
                    FilterChip(
                        selected = y == year,
                        onClick = { year = y },
                        label = { Text(y.toString()) },
                        colors = FilterChipDefaults.filterChipColors(selectedContainerColor = Brand.Tint),
                    )
                }
            }
            if (year == 0) return@Column Message("archive.org lists no dated recordings for this band.")
            Loadable("lma-shows:$artistId:$year", { api.lmaShows(artistId, year) }) { shows ->
                val nights = LiveMusic.nights(shows)
                if (nights.isEmpty()) return@Loadable Message("No recordings in $year.")
                LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
                    nights.forEach { night ->
                        item(key = "night:${night.key}") {
                            Text(LiveMusic.heading(night), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 4.dp))
                        }
                        items(night.recordings, key = { it.id }) { r ->
                            Row(Modifier.fillMaxWidth().clickable { onShow(r.id) }.padding(horizontal = 16.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                                Column(Modifier.weight(1f)) {
                                    Text(r.source.ifBlank { "Recording" }, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    LiveMusic.venueNote(night, r)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 1) }
                                }
                                LiveMusic.rating(r)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, modifier = Modifier.padding(start = 12.dp)) }
                            }
                        }
                    }
                }
            }
        }
    }
}

/** A recording: its night and source, Play show, and its tracks; a track plays the show from there. */
@Composable
fun LmaShowScreen(showId: String, remote: MusicRemote?, onPlaying: () -> Unit, onArtist: (String, Int) -> Unit) {
    val api = LocalContext.current.graph.api
    Loadable("lma-show:$showId", { api.lmaShow(showId) }) { show ->
        val tracks = show.tracks.filter { it.streamUrl.isNotEmpty() }
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
            item(key = "head") {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        show.artist,
                        style = MaterialTheme.typography.headlineSmall,
                        // The band's page, its years and nights, as on the web and the TV.
                        modifier = if (show.artistId.isNotBlank()) Modifier.clickable { onArtist(show.artistId, show.date.take(4).toIntOrNull() ?: 0) } else Modifier,
                    )
                    Text(LiveMusic.night(show.date, show.venue), style = MaterialTheme.typography.titleMedium)
                    if (show.location.isNotBlank()) Text(show.location, color = Brand.Muted)
                    if (show.source.isNotBlank()) Text(show.source, style = MaterialTheme.typography.bodySmall, color = Brand.Muted, maxLines = 4, overflow = TextOverflow.Ellipsis)
                    if (show.streamOnly) Text("The band allows this recording to be streamed, not downloaded.", style = MaterialTheme.typography.bodySmall, color = Brand.Muted)
                    BrandButton("Play show", enabled = remote != null && tracks.isNotEmpty(), onClick = {
                        remote?.playLmaShow(show.id)
                        onPlaying()
                    }, modifier = Modifier.padding(top = 8.dp))
                }
            }
            if (tracks.isEmpty()) item(key = "none") { Message("archive.org lists no audio for this recording.") }
            items(tracks, key = { it.n }) { t ->
                Row(
                    Modifier.fillMaxWidth().clickable(enabled = remote != null) {
                        remote?.playLmaShow(show.id, t.n)
                        onPlaying()
                    }.padding(horizontal = 16.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(t.n.toString(), color = Brand.Muted, modifier = Modifier.width(36.dp))
                    Text(t.title.ifEmpty { "Track ${t.n}" }, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                    if (t.durationS > 0) Text(formatTime((t.durationS * 1000).toLong()), color = Brand.Muted, modifier = Modifier.padding(start = 12.dp))
                }
            }
        }
    }
}
