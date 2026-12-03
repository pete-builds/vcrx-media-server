package io.github.pete_builds.vcrx.tv.ui.components

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathFillType
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathBuilder
import androidx.compose.ui.graphics.vector.path
import androidx.compose.ui.unit.dp

/**
 * The few icons material-icons-core lacks, drawn on its 24 unit grid. Kept here
 * rather than pulling in the much larger extended icon set.
 */
object AppIcons {
    val Pause: ImageVector = icon("Pause") {
        rect(6f, 5f, 4f, 14f)
        rect(14f, 5f, 4f, 14f)
    }

    val Rewind: ImageVector = icon("Rewind") {
        moveTo(11f, 6f); lineTo(11f, 18f); lineTo(2.5f, 12f); close()
        moveTo(20.5f, 6f); lineTo(20.5f, 18f); lineTo(12f, 12f); close()
    }

    val Forward: ImageVector = icon("Forward") {
        moveTo(13f, 6f); lineTo(13f, 18f); lineTo(21.5f, 12f); close()
        moveTo(3.5f, 6f); lineTo(3.5f, 18f); lineTo(12f, 12f); close()
    }

    val Subtitles: ImageVector = icon("Subtitles", evenOdd = true) {
        rect(2f, 4f, 20f, 16f)
        rect(5f, 12f, 4f, 2f)
        rect(11f, 12f, 8f, 2f)
        rect(5f, 15f, 10f, 2f)
        rect(17f, 15f, 2f, 2f)
    }

    val Audio: ImageVector = icon("Audio") {
        moveTo(3f, 9f); lineTo(7f, 9f); lineTo(12f, 4f); lineTo(12f, 20f); lineTo(7f, 15f); lineTo(3f, 15f); close()
        rect(14.5f, 8.5f, 2f, 7f)
        rect(18.5f, 5.5f, 2f, 13f)
    }

    val Movie: ImageVector = icon("Movie", evenOdd = true) {
        rect(3f, 4f, 18f, 16f)
        rect(5f, 6f, 2f, 2f); rect(5f, 11f, 2f, 2f); rect(5f, 16f, 2f, 2f)
        rect(17f, 6f, 2f, 2f); rect(17f, 11f, 2f, 2f); rect(17f, 16f, 2f, 2f)
        rect(9f, 6f, 6f, 12f)
    }

    val Tv: ImageVector = icon("Tv", evenOdd = true) {
        rect(2f, 4f, 20f, 13f)
        rect(4f, 6f, 16f, 9f)
        rect(8f, 18f, 8f, 2f)
    }

    /** IPTV: a set with rabbit ears, which never meet so the even-odd fill stays solid. */
    val Live: ImageVector = icon("Live", evenOdd = true) {
        rect(2f, 7f, 20f, 14f)
        rect(4f, 9f, 16f, 10f)
        moveTo(10.2f, 7f); lineTo(6.2f, 3f); lineTo(7.6f, 1.6f); lineTo(11.6f, 5.6f); close()
        moveTo(13.8f, 7f); lineTo(17.8f, 3f); lineTo(16.4f, 1.6f); lineTo(12.4f, 5.6f); close()
    }

    /** Podcasts: a microphone on its stand. */
    val Podcast: ImageVector = icon("Podcast") {
        rect(9f, 2f, 6f, 11f)
        moveTo(5f, 10f); lineTo(7f, 10f); lineTo(7f, 12f); lineTo(17f, 12f); lineTo(17f, 10f); lineTo(19f, 10f); lineTo(19f, 14f)
        lineTo(13f, 14f); lineTo(13f, 19f); lineTo(16f, 19f); lineTo(16f, 21f); lineTo(8f, 21f); lineTo(8f, 19f); lineTo(11f, 19f)
        lineTo(11f, 14f); lineTo(5f, 14f); close()
    }

    /** Live Music Archive: a concert ticket, its stub torn along the dashes. */
    val LiveMusic: ImageVector = icon("LiveMusic", evenOdd = true) {
        moveTo(2f, 6f); lineTo(22f, 6f); lineTo(22f, 10f); lineTo(20f, 12f); lineTo(22f, 14f); lineTo(22f, 18f)
        lineTo(2f, 18f); lineTo(2f, 14f); lineTo(4f, 12f); lineTo(2f, 10f); close()
        rect(15f, 8f, 1.5f, 2f)
        rect(15f, 11f, 1.5f, 2f)
        rect(15f, 14f, 1.5f, 2f)
    }

    /** Home network (other DLNA media servers): one box wired to two below it. */
    val HomeNetwork: ImageVector = icon("HomeNetwork") {
        rect(9f, 2f, 6f, 5f)
        rect(11.25f, 7f, 1.5f, 4f)
        rect(4.25f, 11f, 15.5f, 1.5f)
        rect(4.25f, 12.5f, 1.5f, 2.5f)
        rect(18.25f, 12.5f, 1.5f, 2.5f)
        rect(2f, 15f, 6f, 5f)
        rect(16f, 15f, 6f, 5f)
    }

    /** More: three dots in a row. */
    val More: ImageVector = icon("More") {
        rect(3f, 10f, 4f, 4f)
        rect(10f, 10f, 4f, 4f)
        rect(17f, 10f, 4f, 4f)
    }

    private fun icon(name: String, evenOdd: Boolean = false, block: PathBuilder.() -> Unit): ImageVector =
        ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f)
            .path(
                fill = SolidColor(Color.Black),
                pathFillType = if (evenOdd) PathFillType.EvenOdd else PathFillType.NonZero,
                pathBuilder = block,
            )
            .build()

    private fun PathBuilder.rect(x: Float, y: Float, w: Float, h: Float) {
        moveTo(x, y); lineTo(x + w, y); lineTo(x + w, y + h); lineTo(x, y + h); close()
    }
}
