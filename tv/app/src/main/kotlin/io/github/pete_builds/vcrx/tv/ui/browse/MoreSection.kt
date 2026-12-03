package io.github.pete_builds.vcrx.tv.ui.browse

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Text
import io.github.pete_builds.vcrx.tv.ui.components.AppIcons
import io.github.pete_builds.vcrx.tv.ui.components.BrandRow
import io.github.pete_builds.vcrx.tv.ui.components.Label

/**
 * More in the rail: podcasts, the audiobook libraries, the Live Music
 * Archive and Home network, one row each. Choosing one opens it, with More
 * still lit in the
 * rail; Back from it returns to the rail, as from any section.
 */
@Composable
fun MoreSection(focus: BrowseFocus, places: List<RailMore.Place>, onOpen: (String) -> Unit) {
    val first = remember { FocusRequester() }
    val list = rememberLazyListState()
    // A list, so many audiobook libraries still scroll the last place into view.
    LazyColumn(state = list, contentPadding = PaddingValues(start = 24.dp, top = 36.dp, bottom = 48.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        item(key = "label") { Label("More", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(bottom = 10.dp)) }
        itemsIndexed(places, key = { _, p -> p.key }) { i, p ->
            BrandRow(
                onClick = { onOpen(p.key) },
                modifier = Modifier.width(420.dp).then(if (i == 0) Modifier.focusRequester(first) else Modifier),
            ) {
                Row(Modifier.padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    Icon(
                        when (p.kind) {
                            RailMore.Kind.Podcasts -> AppIcons.Podcast
                            RailMore.Kind.Audiobooks -> AppIcons.Audio
                            RailMore.Kind.LiveMusic -> AppIcons.LiveMusic
                            RailMore.Kind.HomeNetwork -> AppIcons.HomeNetwork
                        },
                        contentDescription = null,
                        modifier = Modifier.size(22.dp),
                    )
                    Text(p.label, style = MaterialTheme.typography.titleMedium)
                }
            }
        }
    }
    // Keyed on the rail's hand-over too, so choosing More again after Back moves focus in again.
    LaunchedEffect(places, focus.toContent) {
        if (focus.toContent && places.isNotEmpty()) {
            // The first row may have scrolled out of composition: bring it back
            // and let it be laid out before focusing it.
            list.scrollToItem(0)
            withFrameNanos { }
            runCatching { first.requestFocus() }
            focus.toContent = false
        }
    }
}
