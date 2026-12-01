package io.github.pete_builds.vcrx.tv.ui.browse

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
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
 * More in the rail: podcasts, the audiobook libraries and the Live Music
 * Archive, one row each. Choosing one opens it, with More still lit in the
 * rail; Back from it returns to the rail, as from any section.
 */
@Composable
fun MoreSection(focus: BrowseFocus, places: List<RailMore.Place>, onOpen: (String) -> Unit) {
    val first = remember { FocusRequester() }
    Column(Modifier.padding(start = 24.dp, top = 36.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Label("More", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(bottom = 10.dp))
        places.forEachIndexed { i, p ->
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
                        },
                        contentDescription = null,
                        modifier = Modifier.size(22.dp),
                    )
                    Text(p.label, style = MaterialTheme.typography.titleMedium)
                }
            }
        }
    }
    LaunchedEffect(places) {
        if (focus.toContent && places.isNotEmpty()) {
            runCatching { first.requestFocus() }
            focus.toContent = false
        }
    }
}
