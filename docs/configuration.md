# Configuration

All settings are environment variables in `.env`, which Docker Compose
reads from the repository folder. Start from
[`.env.example`](../.env.example).

## Required

| Variable | What it is |
|---|---|
| `JWT_SECRET` | Signs logins and encrypts app passwords. `openssl rand -hex 32`. Without it a random one is made on every start and everyone is signed out on restart; changing it turns app passwords off. |
| `MEDIA_SECRET` | Signs links to audio files; nginx checks them. `openssl rand -hex 32`. Docker passes it to nginx too. |

## Common

| Variable | Default | What it does |
|---|---|---|
| `MEDIA_BASE_URL` | `http://localhost:8080` | The site's public address, e.g. `https://music.example.com`, no trailing slash. Used for full links in link previews and for artwork in Subsonic apps. Tracks play without it. |
| `LASTFM_API_KEY`, `LASTFM_API_SECRET` | off | A Last.fm app ([create one](https://www.last.fm/api/account/create), callback `<site>/lastfm`). Turns on scrobbling. |
| `MUSICBRAINZ` | on | `off` stops asking [MusicBrainz](https://musicbrainz.org/doc/MusicBrainz_API) for artists' genres, where they come from and when they were born or formed. Without it there are no genre pages or genre mixes, except for genres an admin typed in. |
| `SPOTIFY` | on | `off` stops asking Spotify for anything but a playlist imported by its link. Artist pages then show Deezer's fans, pictures, bios, popular tracks and related artists; the wide header, the artist's links and previews of announced albums are gone, and so are play counts, © and ℗ lines and song credits. kaikku asks the way Spotify's own web player does, without an account or an API key; these queries are not a public API and may change or be refused. |
| `LRCRED` | on | `off` stops asking [lrc.red](https://lrc.red/api), a lyrics source with word and syllable timing, backing vocals and duet voices, found by ISRC. Its lyrics are credited where they are shown (the lyrics view links to it). |
| `LRCRED_CONTACT` | empty | An email added to the User-Agent kaikku sends to lrc.red, next to the link to kaikku. lrc.red's terms ask apps for one so they can reach you; without it lrc.red still answers. |
| `AUDIO_KEEP_DAYS` | `3` | Days (1–14) to keep audio nobody plays. It's downloaded again on the next play; uploads and files an admin replaced are kept. |
| `WORKER_CONCURRENCY` | `3` | Downloads at the same time. |
| `DEEZER_PROXY` | off | A second way to Deezer, e.g. Cloudflare WARP as a SOCKS5 proxy. Another IP doubles Deezer's per-IP limit. It is also required if Deezer does not serve the country of the server's IP (`https://api.deezer.com/infos` says `"open":false`). A proxy on the host is `socks5://host.docker.internal:40000`; it must listen on the Docker bridge (172.17.0.1) or 0.0.0.0, not only on 127.0.0.1. |
| `YTDLP_PROXY` | off | A proxy for everything that goes to YouTube: searches, finding the audio and the audio itself. Needed when YouTube refuses the server's IP and every download fails with "Sign in to confirm you're not a bot"; YouTube does this to many data-center addresses. The same proxy as `DEEZER_PROXY` works, e.g. Cloudflare WARP: `socks5://host.docker.internal:40000`. `socks5://`, `socks5h://` and `http://` proxies work. Without a proxy, YouTube cookies uploaded on the admin's "Not found" page usually help too. |
| `SPOTIFY_PROXY` | off | A proxy for Spotify, for when Spotify refuses the server's IP. The same proxy as `DEEZER_PROXY` works. |
| `MEDIA_TTL_SECONDS` | `600` | How long a link to an audio file works. The player renews it; apps don't, so their links to files on disk work for at least a day. |
| `UPLOAD_QUOTA_MB` | `5120` | Own uploads per user, in MB; `0` means no limit. The admin has no limit. |

## Docker

| Variable | Default | What it does |
|---|---|---|
| `HTTP_BIND` | `127.0.0.1` | Where the site listens on the host: `127.0.0.1` for this machine only (behind a reverse proxy), `0.0.0.0` for your network too. |
| `HTTP_PORT` | `8080` | The port on the host. |
| `TRUSTED_PROXIES` | empty | Whose `X-Forwarded-For` tells the visitor's address (it keys the login limits). Empty: a reverse proxy on this machine. Set it to the address or subnet of a reverse proxy on another machine, e.g. `10.0.0.5` (several: space or comma separated). Without it such a proxy makes every visitor share one address. |
| `POSTGRES_PASSWORD` | `kaikku` | The database password inside Docker's network (the database isn't exposed). It's set when the database is created: changing it in `.env` later locks the app out, so change it in Postgres first (`ALTER USER kaikku PASSWORD '…'`). |
| `KAIKKU_VERSION` | `latest` | Image version from ghcr.io: `latest`, or a release without the `v`, such as `0.2.0` or `0.2` (the newest 0.2.x). |
| `YTDLP_UPDATE_HOURS` | `24` | How often the API checks for a new yt-dlp. The first check comes a minute after a start; `0` leaves only that one. |
| `YTDLP_VERSION` | empty | Empty: yt-dlp keeps itself up to date. A version such as `2026.10.26` installs exactly that one and stops the updates, if you'd rather not have new code from PyPI arrive on its own; you then raise it yourself when downloads start failing. |

## Outside Docker

Only for [development](development.md): Docker sets these itself.

| Variable | Default | What it does |
|---|---|---|
| `DATABASE_URL` | `postgres://kaikku:kaikku@localhost:5432/kaikku?sslmode=disable` | PostgreSQL connection. |
| `LISTEN_ADDR` | `:8080` | Where the API listens. |
| `STORAGE_DIR` | `./data/storage` | Audio, covers and uploads. |
| `STAGING_DIR` | `./data/staging` | Unfinished downloads. |
| `STREAM_DIR` | `<STAGING_DIR>/../stream` | Streams of tracks that aren't downloaded yet. |
| `FRONTEND_INDEX` | off | Path to the built `index.html` (`frontend/dist/index.html`); turns on link previews. |
