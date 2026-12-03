# VCRX feature backlog

A running list of features to build over time, in no fixed order. `docs/PLAN.md` holds the milestones and `docs/plans/` the plans being built now; an item here moves into a plan when it is picked up, and gets struck through here with the PR that shipped it.

Each item says what was asked, what exists today, and the shape of the work, so whoever picks it up starts from the real code rather than from scratch.

## Asked for (Pete, 2026-11-30)

### 1. A new loading animation on the TV

**Asked:** something subtle, in the spirit of Plex's loading screen but not a copy of it, with the Matrix feel of the current cursor, but not the blinking cursor and not anything lifted from the film.

**Today:** `tv/.../ui/components/LoadingCursor.kt` draws a blinking green block cursor in the top left after a 150 ms delay. It is the one loading sign in the app; `NoSpinnerTest` keeps spinners out, and the player shows it over video while buffering.

**Recommended direction: "tracking".** VCRX is the video store, so lean on the tape rather than the film. A faint band of phosphor green, a few pixels tall and blurred at its edges, drifts slowly down the screen like a VCR's tracking line, and a short run of characters in the top left scrambles and settles, one character at a time, into `VCRX`, then scrambles again while the load continues. Low contrast, slow (one pass every two to three seconds), never full brightness.

**Shape of the work:** TV only. One composable replacing `LoadingCursor` with the same contract (the 150 ms delay so a fast load shows nothing, the overscan-safe margin, the content description). Two sizes: the full version on empty screens, and the glyphs alone (no band) over video in the player, where a moving band would read as a picture fault. Respect the system's reduce-motion setting with a still frame. Keep `NoSpinnerTest`, and add a check that the old cursor is gone so the two never ship side by side. The web app's `.load-cursor` should follow in the same PR or the next, so the two clients still match.

### 2. Related movies on each movie

**Asked:** related titles on every movie page.

**Today:** no per-title related route. Home's "Because You Watched" row (`becauseYouWatched` in `server/internal/catalog/home.go`) already scores titles of the same kind against one finished title: shared franchise 4, director 3, genre or lead actor 1 each, finished titles skipped. TMDb enrichment and franchise collections already run.

**Shape of the work:** server first, then web and TV. A "More like this" row built only from titles in the library (never a title the server does not have), in this order: the rest of its TMDb collection, then TMDb's recommendations for it filtered to owned titles (fetched during enrichment and stored as ids, so the page makes no TMDb call; check enrichment does not already fetch them), then the local score. Reuse `becauseYouWatched`'s scoring with the page's title as the anchor rather than writing a second one, so the two rows never disagree about what is alike. It goes through the same access policy as every other list, so a restricted profile never sees a title it cannot open, and the access walk in `server/internal/api/access_test.go` covers the new route. Shows can use the same row afterwards.

### 3. A 16x9 thumbnail on the "Up next" countdown

**Asked:** the next episode's widescreen thumbnail on the countdown screen.

**Today:** `player/PlayerScreen.kt` (`Phase.UpNext`) shows text on black: "Up next", the episode code and title, "starts in N s", Play now and Back. The server already serves episode thumbnails, and extracts a frame for any episode without one.

**Shape of the work:** TV only. The next episode's 16x9 thumbnail, its code and title, a short description, and the countdown drawn as a thin green bar filling under the image rather than a number in a sentence. A later step: show it as a card in the corner over the credits instead of cutting to black, using the credits markers that already exist.

### 4. File details behind an expand button

**Asked:** the file's technical details hidden behind a details button instead of always showing.

**Today:** `ui/details/DetailsScreen.kt` and `ShowDetails.kt` both put `FactsList(webFacts(...))` on the page whenever the title has a file. `webFacts` (`ui/details/DetailsFacts.kt`) mixes two kinds of fact: credits and context (Directed by, Written by, Studio or Network, Country, Released or Aired, Ratings) and, per version, the file's own (File, Video, Audio, Subtitles, Size with bitrate and container).

**Shape of the work:** TV only. Split `webFacts` in two. The credits and ratings stay on the page as now. The file facts go behind a "Technical details" button at the foot of the movie and episode pages that opens them in place, closed by default and closed again on Back. Focus lands on the first fact when it opens and returns to the button when it closes. The hero's chips (4K, HDR, audio) stay where they are, since they are the summary.

### 5. Movies library with rows, like TV shows

**Asked:** the Movies section to open on rows (Continue Watching, Recently Added and the rest) the way the TV Shows section does.

**Today:** Movies opens on a sortable grid (`ui/browse/LibrarySection.kt`). TV Shows opens on rows built by `ui/browse/ShowRows.kt` from Home's rows plus genre rows. The server already returns the movie rows this needs: `recently_added_movies:<library>`, Recently Released, Unwatched Gems, genres, and Continue Watching, and collections come from Home's collections row and `GET /api/v1/libraries/{id}/collections`.

**Shape of the work:** TV mostly. A `MovieRows` built the way `ShowRows` is: Continue Watching (movies only), Recently Added, Recently Released, Unwatched Gems, collections, then the top genres, with the full grid and its sort one button away ("All movies"). Reuse the show rows' focus restoring so Back lands on the card you left. A test like `ShowRowsTest` pins the order and the minimum row size.

### 6. A better IPTV screen

**Asked:** a hero section, 16x9 cards or a logo layout for IPTV instead of the plain list.

**Today:** `ui/browse/LiveSection.kt` is one vertical list: number, a 72x40 logo, what is on now with a progress bar, and what is next. Channels already carry a `group` from the playlist, and guide entries carry a title, description and categories.

**Shape of the work:** TV first. A hero at the top for the focused channel: its logo large, what is on now with its description and time left, and what is next. Below it, rows by playlist group of 16x9 channel cards (the logo centred on a tinted tile, the programme title and a progress line under it), plus Recently Watched and Favourites rows at the top. Programme artwork when the guide has it: the XMLTV `icon` would need to be kept by the server, which it does not do today. A full guide grid (channels by time) is a later item.

### 8. ~~Podcasts, Audiobooks and Live Music under "More" on the web and the TV~~ (built in #174)

**Asked (later the same evening):** podcasts and audiobooks on the web app and the TV moved into a "More" menu, and the Live Music Archive with them.

**Today:** the web's top bar (`drawNav` in `server/web/static/js/app.js`) lists Home, every library (an audiobook library among them), IPTV, Podcasts, Live Music and Activity. At phone width a tab bar (`drawTabs`) holds Home, the first movie and the first TV library (else the first two libraries), Search and More, and the More sheet carries everything else: the other libraries, IPTV, Podcasts, Live Music, Activity and Settings. The TV's rail (`tv/.../ui/browse/BrowseScreen.kt`) has an entry each for every library, IPTV, Podcasts and Live Music (since #170).

**Shape of the work:** web and TV. Web: a More menu in the top bar holding Podcasts, Audiobooks (the audiobook libraries) and Live Music, so the bar keeps Home, the video and music libraries, IPTV and (for admins) Activity; the phone's More sheet keeps them as now. TV: one More entry in the rail that opens a small page of those three, each with its icon; Back returns to the rail on More. The More entry shows only when at least one of the three is on for the user, and goes straight to the section when only one is. Keep `drawTabs`' behaviour and the web smoke's nav checks, updated for the new place.

### 9. ~~Podcast and audiobook dashboards on the Android phone and the web~~ (built: phone slice 1 in #178, slice 2 in #179; the web app in #182)

**Asked (later the same evening):** dashboards for podcasts and audiobooks in the phone app, a podcast search, and popular podcasts by category, with the categories each user picks.

**Today:** the phone's Podcasts screen (`android/.../ui/PodcastScreens.kt`, `PodcastsScreen`) lists new episodes and your shows; adding a show is by feed URL or, when the server has `podcasts.search` on, by name through Apple's directory (`server/internal/podcasts/search.go`, which already reads each result's genre). Audiobooks (`ui/AudiobookScreens.kt`, `AudiobooksScreen`) is a grid of books.

**Shape of the work:** server first, then the phone. Podcasts: a dashboard of Continue listening (episodes part way), New episodes, Your shows, then Popular rows for the categories this person picked, from Apple's public podcast charts by genre (not yet checked: which Apple endpoint still serves a chart per genre; confirm before building), fetched by the server and kept a few hours (the phone never contacts Apple, as with search today), each show one tap from subscribing; a search box at the top. The categories are a per-person setting (Comedy, News, True Crime, Sports, Music, Technology and the rest of Apple's top-level genres), chosen on first open and changeable later. Only when `podcasts.search` is on, since it sends requests to Apple. Audiobooks: Continue listening, Recently added, then by author or series. The web app can share the server routes later.

**Slice 1 (built, phone and server):**

- **Pick categories.** The first time someone opens Podcasts on the phone (with `podcasts.search` on), they pick the categories they care about from Apple's 19 top-level podcast genres, or skip; Categories on the Popular tab changes them later. Picks are each person's own, kept on the server (`GET`/`PUT /api/v1/podcasts/categories`), so profiles sharing a phone keep their own.
- **Popular rows.** The Podcasts screen's Popular tab shows a "Popular in <category>" row for each pick, in the order picked, up to 20 shows each from Apple's top podcasts chart for that genre (`GET /api/v1/podcasts/charts/{genre_id}`; the server fetches the chart once however many ask, keeps it 4 hours and keeps showing the last good one while Apple fails, and leaves out shows Apple marks explicit for a kids profile). Each show is one tap from subscribing, and then reads Subscribed and opens the show.
- **Search on top.** A search box sits at the top of the Podcasts screen and searches Apple's directory by name through the server, as Add podcast already did, each result one tap from subscribing.

**Slice 2 (built, phone and server):**

- **Podcasts dashboard.** One scrolling page in place of the tabs: the search box on top (with `podcasts.search` on), Continue listening, New episodes (the first five, then "All new episodes"), Your shows, then the Popular rows. An empty row is not drawn, nor a Popular row whose chart is empty.
- **Continue listening.** `GET /api/v1/podcasts/continue`: the person's episodes part way through (a place saved, not played), only from shows they subscribe to, most recently listened first, at most 20, under the same rules as every podcast route (accounts and profiles only, nothing explicit for a kids profile). On the phone each card shows the episode's artwork, how far through it is and the time left, and one tap plays it from where it stopped.
- **Subscribed comes from the server.** Search results now carry `subscribed` and `podcast_id` as Popular rows do. The phone's subscribe tracker (`music/PodcastSubscribing.kt`) keeps only what is running, errors, and a mark for a show subscribed since a row was loaded; every finished subscribe or unsubscribe moves a revision on, every row reloads, and the server's answer replaces the mark. Unsubscribe from a show page runs on the app's scope through the same tracker, so pressing Back or turning the phone mid-call no longer leaves the show marked Subscribed, and a slow subscribe answer that lands after an unsubscribe is overruled by the next reload.
- **Audiobooks dashboard.** Continue listening, Recently added, then a row for each of the library's biggest series and authors (up to three of each, two books or more), with All books (the full grid and its sorts) one button away. Built from the existing routes: one `books?sort=added&limit=20` call gives Recently added and the library's series and authors with their counts, and each series or author row is one capped call (`author=` or `series=`, `limit=20`). No new server route.

**Web (built, web app and a small server change):**

- **Podcasts dashboard** (`server/web/static/js/views/podcasts.js`): the same order as the phone's. The search box on top and Popular at the end only with `podcasts.search` on; Continue listening cards resume with one click; the first five new episodes, then All new episodes; Your shows as a row; adding by feed URL and OPML at the foot. The category picker opens in the page on first open (Save or Skip, which saves a choice of none) and from Categories. Subscribe on a search result or Popular card reads Subscribed, a link to the show, from the server's own list of the person's shows (`GET /api/v1/podcasts`, matched by feed URL as the server marks search and charts), which reloads after every subscribe with Continue listening and New episodes. So the label is the server's word, a show unsubscribed on its page reads Subscribe again on return, and a subscribe never searches again. The phone tracker's leftovers in #181 do not arise: the web page keeps no marks of its own beyond the one subscribe answer it is waiting on.
- **Audiobooks dashboard** (`views/audiobooks.js`): `#/audiobooks/<id>` is the dashboard and `#/audiobooks/<id>/all` the full grid (an older address with filters still opens the grid). The same rows as the phone, built the same way, except that each series or author row asks with `facets=0`, a new option on the books list that leaves out the library's author and series lists, which the first request already brought (#180), and Continue listening asks the library's own books in progress (`state=in_progress&sort=recent`) rather than every library's.
- **Smoke test:** `scripts/web-smoke.mjs` now drives both dashboards against `scripts/dev-server.sh`, whose `vcrx dev-feeds` stands in for Apple's directory (search, charts and lookup) for three invented shows: picking a category, subscribing from Popular with a real click, search marks, no second search on subscribe, the label after an unsubscribe, resuming from Continue listening, the page with search off, and the audiobook rows and their requests.

**Still to build:** the phone's per-row audiobook calls could pass `facets=0` too (#180). Android Auto's Continue listening could read `/podcasts/continue` instead of filtering episodes on the phone.

## Asked for earlier (Pete, 2026-11-03)

### 7. Invites per person, not per device

**Asked:** "save this for later". An invite link should cover the person it was sent to, not only the first browser that opens it.

**Today:** an invite is single-use by design, because the link is the credential (`server/internal/invites/invites.go`, `ErrInvalid` "used already, revoked, or expired"). Redeeming it signs in one browser as its own device principal until the invite's expiry. That bites when a friend opens the link in an app's built-in browser (Messages, Gmail, Instagram) and then in Safari, in a private window, after clearing cookies, or on a second device: each needs a new invite from the owner.

**Shape of the work:** server and web. (1) One invite covers up to about three devices within its first 7 days, and each redemption is its own device principal that Settings > Devices lists and revokes on its own, so revoking one never signs out the others. Keep the race guard in `Redeem` so two devices opening the link at once cannot exceed the count. The allowance is for ordinary device invites (`Mint`) only: a tape loan (`server/internal/loans`, one borrower and one loan per copy, `docs/PLAN.md` milestone 9 "Lend a tape") and a friend's server link (`MintPeer`) stay single-use. (2) A spent link sends a browser that is already signed in to Home, and anyone else sees "ask the owner for a new link" rather than the bare error. (3) TVs keep using the pairing flow (code on the TV, approve on a phone) as the obvious path, and the invite page says so. The access walk (`server/internal/api/access_test.go`) and `server/internal/invites/invites_test.go` cover the count, the window, revoking one device of several, and a loan or server invite refusing a second redemption. When it ships, update milestone 9 item 1 in `docs/PLAN.md`, which says invites are single-use. Stopgap until then: send a fresh link and tell the friend to open it in Safari or Chrome directly and bookmark the server.

## Suggested (Claude, 2026-11-30, not yet asked for)

These came from reading the code and the plan for gaps. None is agreed; each needs Pete's yes before it is built.

1. **Google TV's own home screen.** Put VCRX's Continue Watching and Up Next into Google TV's "Continue watching" row through the Watch Next API, so an episode can be resumed from the TV's home screen without opening the app first. The app does not use it today. TV only.
2. ~~**Live Music Archive on the TV.**~~ Built as plan step 4 in `docs/plans/2026-11-24-logins-and-stores.md` (the TV half; the phone follows).
3. **Friends' titles on the TV.** Milestone 9 says the TV app does not show titles from linked servers yet; the web app does.
4. **A screensaver from the library.** Slow crossfades of backdrops from what is in the library, with the title in the corner, as a Google TV screensaver (a DreamService), so an idle TV advertises the shelf.
5. **Image subtitles on the TV.** `docs/PLAN.md` lists burn-in of image subtitles (PGS, the kind on most 4K discs) as still to come; until it lands, those subtitles do not show on the TV.
