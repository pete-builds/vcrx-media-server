package io.github.pete_builds.vcrx.tv.ui.music

import androidx.compose.runtime.staticCompositionLocalOf
import androidx.navigation.NavController
import androidx.navigation.NavGraphBuilder
import androidx.navigation.compose.composable
import androidx.navigation.toRoute
import io.github.pete_builds.vcrx.tv.ui.dlna.DlnaFolderScreen
import io.github.pete_builds.vcrx.tv.ui.lma.LmaArtistScreen
import io.github.pete_builds.vcrx.tv.ui.lma.LmaShowScreen
import io.github.pete_builds.vcrx.tv.ui.podcasts.PodcastShowScreen
import kotlinx.serialization.Serializable

@Serializable
data class MusicAlbumRoute(val albumId: Long)

@Serializable
data class MusicArtistRoute(val artistId: Long)

@Serializable
object NowPlayingRoute

@Serializable
data class PodcastShowRoute(val podcastId: Long)

/** A band in the Live Music Archive; [year] 0 opens on its latest year. */
@Serializable
data class LmaArtistRoute(val artistId: String, val year: Int = 0)

@Serializable
data class LmaShowRoute(val showId: String)

/** A folder on a media server on the home network: the server's UDN, the folder's object id, and its title. */
@Serializable
data class DlnaFolderRoute(val udn: String, val objectId: String, val title: String)

/** Navigation between the music screens, kept apart from AppActions. */
class MusicNav(private val nav: NavController) {
    fun openAlbum(albumId: Long) = nav.navigate(MusicAlbumRoute(albumId))

    fun openArtist(artistId: Long) = nav.navigate(MusicArtistRoute(artistId))

    fun openPodcast(podcastId: Long) = nav.navigate(PodcastShowRoute(podcastId))

    fun openLmaArtist(artistId: String, year: Int = 0) = nav.navigate(LmaArtistRoute(artistId, year))

    fun openLmaShow(showId: String) = nav.navigate(LmaShowRoute(showId))

    fun openDlnaFolder(udn: String, objectId: String, title: String) = nav.navigate(DlnaFolderRoute(udn, objectId, title))

    /** Now Playing once on the stack: opening it again returns to the same screen. */
    fun openNowPlaying() = nav.navigate(NowPlayingRoute) { launchSingleTop = true }
}

val LocalMusicNav = staticCompositionLocalOf<MusicNav> { error("MusicNav not provided") }

/** The music screens, added to the app's NavHost. */
fun NavGraphBuilder.musicScreens() {
    composable<MusicAlbumRoute> { entry -> MusicAlbumScreen(entry.toRoute<MusicAlbumRoute>().albumId) }
    composable<MusicArtistRoute> { entry -> MusicArtistScreen(entry.toRoute<MusicArtistRoute>().artistId) }
    composable<NowPlayingRoute> { NowPlayingScreen() }
    composable<PodcastShowRoute> { entry -> PodcastShowScreen(entry.toRoute<PodcastShowRoute>().podcastId) }
    composable<LmaArtistRoute> { entry -> entry.toRoute<LmaArtistRoute>().let { LmaArtistScreen(it.artistId, it.year) } }
    composable<LmaShowRoute> { entry -> LmaShowScreen(entry.toRoute<LmaShowRoute>().showId) }
    composable<DlnaFolderRoute> { entry -> entry.toRoute<DlnaFolderRoute>().let { DlnaFolderScreen(it.udn, it.objectId, it.title) } }
}
