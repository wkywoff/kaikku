# How it works

```
Browser / app ──HTTP(S)──▶ nginx
                           ├─ /              the web app (frontend/dist)
                           ├─ /api/, /rest/  → API
                           ├─ /media/covers/ custom covers and photos, public
                           └─ /media/        audio by signed link (secure_link, Range)

API ──────────── PostgreSQL ──────────── worker
 ├─ Deezer catalog + admin edits          ├─ yt-dlp: find and download
 ├─ streams tracks not downloaded yet     └─ ffmpeg: remux, measure loudness
 ├─ Deezer images via /api/img
 ├─ lyrics, Last.fm scrobbling, MusicBrainz, Spotify numbers
 └─ Subsonic API for apps
```

Two Go processes share one database: the **API** answers the site and the
apps, the **worker** downloads audio. nginx serves the web app and the
downloaded files.

## Catalog

Everything you browse (search, artists, albums, covers) comes from Deezer's
public API, no key needed. Pages are built from Deezer's answers with the
admin's edits on top (`internal/api/overlay.go`). Everything is keyed by
Deezer ID, so namesakes never merge. Your own uploads get `k…` IDs and sit
next to the catalog. A release's songs can come from audio files or from a
YouTube link: a video adds one song, a playlist adds each of its videos (up
to 100), downloaded one at a time like files; a song's audio can be replaced
from a YouTube video too.

Deezer allows 50 requests per 5 s per IP, shared by the API and the worker;
`internal/deezer` keeps to its share. Subsonic apps and imports get their
own part of the limit so they can't starve the site. Tracks, albums,
tracklists and artist pages are cached in the `deezer_cache` table, so the
cache survives restarts. `DEEZER_PROXY` adds a second IP and doubles the
limit.

Deezer names a song's guests only when asked about that song. An album opened
for the first time waits 0.3 s for them and shows; the rest are asked for in the
background, at half the limit at most, and appear on the open page.

Labels sometimes delete a release from Deezer and put it out again under new
IDs. Every saved song (liked, in a playlist, played in the last 180 days, or
downloaded with a saved album) is checked every two weeks
(`internal/api/reissues.go`, table `track_checks`): if its release is gone, the
same recording is looked up by ISRC, and the saved song then shows the cover and
album of the new one. Without a new one the dead cover is dropped, because
Deezer's image server answers for it with a gray placeholder. What was saved
isn't rewritten, and a release an admin edited stays as it is. The old and the
new ID share the like (view `song_versions`) and count as one song in the mixes.
A song that is gone from Deezer keeps playing, and its plays, scrobbles and
lyrics use the saved copy of its details.

A deleted release still opens (`internal/api/gone_albums.go`), with the songs
kaikku knows from likes, playlists, plays and downloads. Once that check has
found all of them again, most of them on one release with the same title, that
release opens instead.

The releases of followed artists for "New releases" are asked for in the
background every few hours (`internal/api/releases.go`), so Home doesn't wait
for Deezer. If that fails, the last lists are shown, up to a week old.

Deezer withholds lists (discographies, top tracks, search) from IPs in
countries it doesn't serve, with answers that look like empty results. The API
asks `/infos` about each way out at start and every 5 minutes, and doesn't send
lists through a closed one. If the server's own IP is closed, discographies,
top tracks and search need `DEEZER_PROXY`; with no open way out they fail
instead of showing empty pages. Single albums, tracklists, artists and tracks
are still served to a closed IP, so they use it too when the open way out has
no room left. Such an IP may be told that a release doesn't exist when it only
isn't sold in that country, so this answer is checked through the open way. When
the proxy is the only open way, a request that fails quickly is tried through it
once more before it rests for 10 seconds. Changes are logged as
`deezer: direct is closed`. The worker only looks up single tracks, so it stays
on the direct IP.

Genres and facts about an artist (where they come from, when they were born
or formed) come from MusicBrainz, one request a second. A Deezer artist is
matched by the ISRCs of their top tracks, or else by name, and only when one
of their MusicBrainz release groups has the title of a Deezer release: no
genres is better than a namesake's. Artists people play, like or follow are
checked in the background every 15 minutes and again after 60 days (14 if
MusicBrainz didn't have them, `artist_facts`); an artist page opened before
that asks for its own artist. Genres an admin types in stay.

Monthly listeners and followers come from Spotify, through the queries its
web player makes (no account or API key): an anonymous token from an embed
page and query names read from the player's scripts, both renewed when
Spotify stops accepting them. If those queries fail, the numbers come from
the artist's page, and everything else stays as it was. A Deezer artist is
matched by searching Spotify for the ISRCs of their top tracks, or of the
first songs of their releases when Deezer has no top for them
(`spotify_artists`). It takes the Spotify artist with the same name, accents
aside; failing that, one artist who is on every song found, which catches
names spelled in another script. With no ISRC found, it searches Spotify by
name and takes the only namesake who shares a release title with Deezer.
Artists people play, like or follow are matched in the
background once; those played in the last 30 days get fresh numbers once a
day, and a miss among them is tried again after 14 days. Everyone else keeps
the numbers they had until someone opens their page, which asks for its own
artist when the numbers are a day old.
Without a match the page shows Deezer fans, as before. A matched artist
shows the picture they chose on Spotify (through `/api/img/spotify/`, like
Deezer's images) instead of Deezer's, which is often an album cover, and
Spotify's bio when Deezer has none; a picture or bio an admin set still wins.
When the artist has a wide header image on Spotify, the page shows it as a
banner with the round picture overlapping its edge (through
`/api/img/spotify-header/`, in two widths); Settings can switch it to a
poster: the picture across the page with the name in large letters over it.
In the artist editor an admin can upload their own header (kept in
`covers/headers/`), remove the header, or go back to Spotify's.

Related artists come from Spotify first (up to 20), then Deezer's fill the
list; this feeds the artist page, "You might like" on Home and Subsonic apps.
Each Spotify artist is found on Deezer in the background once
(`spotify_deezer`): an artist kaikku already matched, or a Deezer artist with
the same name whose songs Spotify credits to that artist. A namesake whose
songs belong to someone else is skipped; a sole namesake Spotify can't
confirm either way is taken. Misses are tried again after 30 days. An admin can paste the
right Spotify link in the artist editor, or clear it; that stays, and related
lists follow it.

Popular tracks on the artist page (and Subsonic's top songs) are the songs
played most on kaikku in the last 30 days, then Spotify's top 10 for that
artist, then Deezer's top. Each Spotify track is found on Deezer by its ISRC,
which the web player's track metadata gives, in the background and right after
an artist's numbers are refreshed (`spotify_tracks`); tracks are checked again
after 30 days. Deezer often has one recording under several IDs (a single and
its album); the list shows it once: same ISRC, or same title and length (±3 s).

An album announced on Spotify shows on the artist page before Deezer has it
("Coming soon", in place of the latest release), with a preview page at
`/artist/<id>/upcoming`: cover, date, track list and label. The announcement
arrives with the artist's daily numbers and its songs and label take two more
queries (`spotify_artists.upcoming`). Songs already out as singles are found
on Deezer by title and length and play; the rest are gray. An album that comes
out at midnight local time shows only its date, one that comes out everywhere
at once shows the time too. The lines under the track list give the official
date, as on any release. The announcement gives way to a Deezer release with
the same title dated within a week of it, or to the one with the UPC Spotify
shows after the release, asked for at most every 10 minutes when someone opens
the page: Deezer may have the album before it lists it for the artist; if
Deezer doesn't have one, it stays for 30 days after the release.

Album pages show how many times each song was played on Spotify, the album's
© and ℗ lines, and Spotify's label name instead of Deezer's, which is often
transliterated (АГОНИЯ shows as AGONIYa). A Deezer album is found on Spotify
by its UPC, or, when the stores were given different UPCs, by the ISRC of one
of its first two songs plus the same album title (`spotify_albums`); songs
are paired by position and length (±3 s), then by title and length. In a
tracklist an admin edited, the title goes first, since its positions no
longer match Spotify's. An album is looked up when its page is opened, and
albums played in the last 30 days get fresh numbers once a day. An album
missing on Spotify is looked for again after 14 days, or the next day while it
is new. In the release editor an admin can paste the right Spotify album link
or clear it; that stays, and the album's songs then take their credits from it
too.

"Credits" in a song's menu shows who made it, by role, and its source (label
or distributor), from the query Spotify's own credits dialog uses. The song is
found on Spotify through an album linked by hand, the top-tracks table, its
matched album or its ISRC, in that order. The answer is kept for 30 days, an
empty one for a day (`spotify_credits`), or until one of these finds a
different song on Spotify, and people kaikku knows link to their pages.

## Downloads

Jobs live in `ingest_jobs` (`pending → processing → done/failed`), one per
Deezer track; the worker runs three at a time. Likes, saved albums and
playlists queue their tracks. A track played before it's downloaded is
fetched by the API while it streams to you, and the finished file goes to
the worker, so nothing is downloaded twice. The API fetches three such
tracks at a time; the next place goes to one somebody is listening to, then
to the newest, so tracks skipped before they started don't hold up the one
you stop on. Failed jobs are retried about
once a day, three times at most; the rest show up on the admin's "Not
found" page. When YouTube refuses the server itself ("Sign in to confirm
you're not a bot"), the failures don't count: one such job is tried again
every hour, and as soon as one downloads, the rest are queued again.
"Not found" then says how to fix it: `YTDLP_PROXY`, or YouTube cookies
uploaded on that page (also in advance). Only their youtube.com cookies
are kept, in `/data/youtube-cookies.txt`; each yt-dlp run gets a copy of
its own, because yt-dlp writes the cookies back when it exits. After an
upload the server asks YouTube for a video it refused and, if it gets it,
queues the refused songs again at once.

The cookies are used only when YouTube asks to sign in: it refuses the
server, or the video is 18+, for channel members or private. Signed in,
yt-dlp can't use its fast clients, and finding the audio takes about 10 s
instead of 2. So every request goes without them first and again with
them on such an answer; while YouTube refuses the server without them,
they go first for half an hour. 18+ videos also need the account to have
confirmed its age with Google, otherwise YouTube still says no.

Most of those 10 s go to solving the challenge in YouTube's player. The
warm helper keeps the last few prepared players on disk, so while YouTube
serves the same ones, finding the audio signed in takes about 3 s.

**Disk.** Audio nobody played for `AUDIO_KEEP_DAYS` is deleted and
downloaded again from the same video on the next play. Uploads and files an
admin replaced stay. Deezer images aren't stored at all. Tracks with the
same ISRC share one file.

**Audio.** YouTube's format 140 (AAC, about 128 kbit/s) plays everywhere,
iOS Safari included, so it's only remuxed into `.m4a` (`+faststart`),
never re-encoded. If it's missing, the audio is encoded to AAC 192k.
Loudness is measured once and stored; the player uses it when volume
normalization is on (−14 LUFS).

## Picking the recording

`internal/ytdlp` searches YouTube for "artist title", then with featured
artists, with "topic", with "audio", then "artist album", up to 15
candidates per query. A candidate must:

- be within 4 s of Deezer's duration;
- share more than half of the title's words, ignoring "(feat. …)",
  "- Remastered" and the like;
- on a `<Artist> - Topic` channel, have most of its words in the track
  title (otherwise it's another song by the same artist);
- not be live, a cover, karaoke, sped up and so on, unless the track is.

Topic channels win, then the artist's own channel, then word overlap. If
nothing fits, the job fails: wrong audio is worse than none.

A "warm" Python helper keeps yt-dlp loaded in the API, so a track that
isn't downloaded yet starts in a second or two instead of waiting for
yt-dlp to start. After half an hour without work it's turned off to free
its memory, and started again when someone opens the site or an app after
a break.

## Lyrics

`internal/lyrics` asks Deezer, LRCLIB and lrc.red (by ISRC) at once,
unless `LRCRED=off`. Word-by-word timing beats line
timing, line timing beats plain text; lrc.red's word timing beats Deezer's.
Results are stored per recording. "Not found" is rechecked after a week,
lyrics without word timing (or with it, but not from lrc.red) after a month.
For releases younger than two weeks it's four hours and a day, since the
sources often get the text after the song is out. A text that is already
known is shown at once, and a better one is looked for in the background.

## Apps

`/rest/` speaks the Subsonic API with OpenSubsonic extensions
(`internal/api/subsonic*.go`), reusing the site's handlers, so apps see the
same library. Apps sign in with an app password from Settings → Apps. They
send md5(password + salt), so the password is stored encrypted with a key
derived from `JWT_SECRET`, not hashed. Details: [subsonic.md](subsonic.md).

## Audio links

Downloaded files are served by nginx, not the API. The API hands out links
signed with `MEDIA_SECRET` that expire after `MEDIA_TTL_SECONDS` (after a
day for apps, which don't renew them); nginx's `secure_link` checks them, so
a link can't be guessed or reused for long.
The links are relative, so a track plays at whatever address the site is
opened at.
