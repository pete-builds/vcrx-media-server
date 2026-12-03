# Logins for other people, and the store apps

Goal: someone who is not the author can install VCRX on their own server, get the TV and phone apps from Google Play, and sign in without a terminal. Friends watching someone else's server keep joining by invite link, which already works.

Decided 2026-11-24:

- Both audiences: friends on an existing server (invites, unchanged) and new owners running their own server.
- Google Play for the Google TV and phone apps, published under an organization developer account. No Fire TV for now: older Fire OS devices could take the same APK, and the newer Vega OS devices cannot run Android apps at all.
- Watching away from home stays free of any central service. Setup points new owners at Tailscale; the domain, port forward and Caddy route in `INTERNET-ACCESS.md` stays for experts.

## Features, in build order

Each one is a sentence an owner can check by using the app. One per session, finished end to end and exercised in a real browser or on a TV before the next starts.

1. **First-run setup.** Opening a brand-new server in a browser on its own network shows Set up, which creates the admin and lands in Settings, Libraries, signed in; from the internet, or once any account exists, it never appears. *Built 2026-11-24 (`server/internal/api/setup.go`, `scripts/setup-smoke.sh`).*
2. **Add a library in the web app.** An admin adds Movies, TV, Music or Audiobooks by choosing a folder under the mounted media, and the first scan starts; no YAML edit. *Built 2026-11-30 (`server/internal/admin/folders.go`, Settings > Libraries > Add a library; `scripts/setup-smoke.sh` adds one in headless Chrome).*
3. **Live Music Archive in the web app.** A signed-in person searches archive.org's Live Music Archive for a band, picks a year, opens a recording of a night, and plays it in the music bar, streamed through the server from archive.org's MP3 copies; nothing is stored or offered for download. Off until `live_music_archive.enabled`. Added 2026-11-30 at Pete's request ("add live music archive support", "add api support": archive.org's API, nothing downloaded). *Built 2026-11-30 (`server/internal/lma`, `web/static/js/views/lma.js`; `scripts/web-smoke.mjs` plays a show from the fake archive.org that `vcrx dev-feeds` serves).*
4. **Live Music Archive on the TV and phone.** The same search, years and shows in the Google TV and phone apps. Added 2026-11-30. Not in Android Auto: dropped 2026-11-30, since Google would not approve it. *Built 2026-11-30: the TV (`tv/.../ui/lma/LmaScreens.kt`, `music/LiveMusic.kt`) and the phone (`android/.../ui/LmaScreens.kt`, played through `auto/PlaybackService.kt` as `lma:` ids). Not yet tried on a TV or a phone.*
5. **DLNA server, for chosen libraries.** Smart TVs, consoles, VLC and Kodi on the home network find VCRX and play from it without a VCRX app. DLNA has no sign-in, so it is off until an admin turns it on in Settings and ticks the libraries it shares; anything shared plays for any device on the network, and per-user limits, invites and stream-only rules do not apply to it. Never offered beyond the local network. Needs a change to nix1's `vcrx_egress` rules (SSDP replies to LAN devices), shown to the owner before it is made. Added 2026-11-30. *Built 2026-12-03 (`server/internal/dlna`, Settings > DLNA in `web/static/js/views/dlna.js`, migration `0025_dlna.sql`): its own port (3751 by default, changeable in Settings at runtime), SSDP on UDP 1900 only on the home interfaces, no transcoding, no event callbacks. Tested with unit and socket tests; nix1's `vcrx_egress` change (UDP from source port 1900 to the LAN, and to 239.255.255.250:1900) is still to be shown to the owner and made before it works there.*
6. **The VCRX apps browse other DLNA servers.** The TV and phone apps list DLNA media servers on the home network (a NAS's media server, for example) beside VCRX and play from them. Added 2026-11-30. *Built 2026-12-03: one client copied into both apps (`tv/.../dlna`, `android/.../dlna`: SSDP, descriptions, ContentDirectory Browse with paging, DIDL-Lite, LAN-only address rules), Home network under More on the TV (`ui/dlna/DlnaScreens.kt`) and the phone (`ui/DlnaScreens.kt`), videos in each app's player and songs in its music player (`music/HomeNetworkQueue.kt` on the TV, `dlna:` ids in `auto/PlaybackService.kt` on the phone). Tested with unit tests, a fake server on loopback and VCRX's own dev DLNA server; not yet tried on a TV, a phone or a real NAS.*
7. **Add an IPTV provider in the web app.** An admin pastes a playlist (M3U) link or file path and an optional guide (XMLTV), sets the provider's connection limit, and the channels and guide load without a restart; providers can be edited and removed the same way. A link with a password in it is stored on the server and never shown back in full. Sources already in `vcrx.yaml` keep working. Added 2026-11-24.
8. **The TV and phone find the server.** On a new install the apps list VCRX servers on the home network (mDNS, `_vcrx._tcp`) and connect with one press; typing an address stays as the fallback.
9. **Self-service account.** A signed-in person changes their own password and sees and signs out their own devices, in the web app and both apps.
10. **Away from home, the easy way.** Settings shows whether the server is reachable over Tailscale and walks an owner through it; the store listing and README say what works where.
11. **Store build.** CI builds signed Android App Bundles for the TV and phone apps; a privacy policy page is published; store artwork and screenshots come from the brand kit.
12. **Reviewer demo server.** A small public server holding only public-domain films, with a demo account for Google's reviewers, kept separate from any real library.
13. **Google Play.** Internal test, then closed test, then production, for both apps.

## Store notes

- One Play developer account covers Google TV and phone. A new personal account must run a closed test with at least 12 testers for 14 days before production; an organization account is exempt but needs a D-U-N-S number.
- Play App Signing: to let an existing sideloaded install update from the store without uninstalling, upload the current signing key to Play rather than letting Play generate a new one. The key never goes in this repo.
- The TV app already meets the basics Play checks for TV: Leanback launcher, no touchscreen requirement, banner, D-pad navigation. Still to verify against the current Android TV app quality guidelines before submission.
- Google's developer verification for sideloaded apps reaches TV devices in 2027; a Play developer account covers it.
