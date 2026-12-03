package io.github.pete_builds.vcrx.mobile.dlna

/**
 * Who gets Home network (other DLNA servers), the same rule on the TV and the
 * phone: an account or an adult household profile, once the server has said
 * who this is. Fails closed: while that is unknown (offline, not yet asked,
 * the profile list unreadable) Home network is not offered. Kid profiles
 * never get it, since another server's files carry no ratings for VCRX to
 * check; an adult profile with a rating cap does (a known gap, in
 * SECURITY-AND-PRIVACY.md). An invited device is a guest of VCRX only.
 */
object HomeNetworkAccess {
    /**
     * [known]: the server answered who this is in this session. [invited]: an
     * invited device. [kid]: whether this session's profile is a kid's, null
     * while unknown ([kidOf]).
     */
    fun allowed(known: Boolean, invited: Boolean, kid: Boolean?): Boolean = known && !invited && kid == false

    /**
     * Whether this session is a kid profile, from GET /api/v1/profiles:
     * [kids] maps each household profile's id to its kid flag, [currentId] is
     * the profile the server says this device is, else [userId] from GET /me.
     * An account outside the household is no kid. Null when the list could not
     * be read or nobody is known.
     */
    fun kidOf(kids: Map<Long, Boolean>?, currentId: Long?, userId: Long?): Boolean? {
        if (kids == null) return null
        val id = currentId ?: userId ?: return null
        return kids[id] ?: false
    }

    /**
     * Whether the phone's player resolves a Home network media id for a
     * controller: only for the app's own screens ([controllerPackage] is
     * [ownPackage]), never Android Auto or another app, and only while the
     * session may have Home network at all.
     */
    fun mayPlay(controllerPackage: String, ownPackage: String, allowed: Boolean): Boolean =
        allowed && controllerPackage == ownPackage

    /**
     * Whether a player's queue ([mediaIds] and item addresses) holds a Home
     * network file, so a change of profile or a sign-out must stop it: the
     * next person may be a kid, or not signed in at all.
     */
    fun holdsHomeNetwork(mediaIds: List<String>): Boolean = mediaIds.any { it.startsWith("dlna:") || DlnaUri.isMarked(it) }
}
