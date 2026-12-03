package io.github.pete_builds.vcrx.mobile.music

import io.github.pete_builds.vcrx.mobile.music.AudiobookDashboard.Group
import io.github.pete_builds.vcrx.mobile.net.AudiobookBook
import io.github.pete_builds.vcrx.mobile.net.AudiobookFacet
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AudiobookDashboardTest {
    @Test
    fun continueListeningIsThisLibrarysBooks() {
        val started = listOf(AudiobookBook(1, "A", libraryId = 4), AudiobookBook(2, "B", libraryId = 5), AudiobookBook(3, "C"))
        assertEquals(listOf(1L, 3L), AudiobookDashboard.continueRow(started, 4).map { it.id })
    }

    @Test
    fun theBiggestSeriesThenTheBiggestAuthors() {
        val series = listOf(
            AudiobookFacet("Discworld", 12),
            AudiobookFacet("Earthsea", 6),
            AudiobookFacet("alpha", 6),
            AudiobookFacet("Lonely", 1),
            AudiobookFacet("", 9),
            AudiobookFacet("Expanse", 9),
        )
        val authors = listOf(AudiobookFacet("Le Guin", 8), AudiobookFacet("Pratchett", 14), AudiobookFacet("One Book", 1))
        assertEquals(
            listOf(
                Group(Group.Kind.SERIES, "Discworld"),
                Group(Group.Kind.SERIES, "Expanse"),
                // A tie goes by name, ignoring case.
                Group(Group.Kind.SERIES, "alpha"),
                Group(Group.Kind.AUTHOR, "Pratchett"),
                Group(Group.Kind.AUTHOR, "Le Guin"),
            ),
            AudiobookDashboard.groups(series, authors),
        )
        assertEquals("Discworld series", Group(Group.Kind.SERIES, "Discworld").title)
        assertEquals("By Le Guin", Group(Group.Kind.AUTHOR, "Le Guin").title)
        assertTrue(Group(Group.Kind.SERIES, "X").key != Group(Group.Kind.AUTHOR, "X").key)
    }

    @Test
    fun aRowOfOneBookIsNoRow() {
        assertEquals(emptyList<Group>(), AudiobookDashboard.groups(listOf(AudiobookFacet("Solo", 1)), listOf(AudiobookFacet("Once", 1))))
        assertEquals(emptyList<Group>(), AudiobookDashboard.groups(emptyList(), emptyList()))
    }

    @Test
    fun atMostThreeOfEach() {
        val many = (1..10).map { AudiobookFacet("S$it", 20 - it) }
        val groups = AudiobookDashboard.groups(many, many)
        assertEquals(listOf("S1", "S2", "S3", "S1", "S2", "S3"), groups.map { it.name })
    }
}
