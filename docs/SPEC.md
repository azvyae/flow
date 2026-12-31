# Swara: specification

Swara is an open source (MIT) desktop music player for **local files** and **Spotify**, built to keep audio lossless from the source to the device. Go 1.27, Wails 3.2 (system webview), Svelte 5. Released for Linux, macOS and Windows.

## 1. What it is for

- Play local lossless files bit-perfect: no resampling, no volume scaling, device switched to the file's sample rate, optional exclusive access.
- Play Spotify, including Spotify Lossless, through **Spotify Soloist** (Spotify's official headless player), controlled from Swara's own interface.
- Show the **signal path** honestly: source format, what is sent to the device, whether it is bit-perfect and why not, and the Bluetooth codec. On Linux, let the user pick **LDAC** and its quality.
- Feel light and fast, and follow Apple's Human Interface Guidelines.

## 2. Scope of 0.1.0

In:

- Local library: folders, scan, tags, artwork, albums, artists, songs, recently added, search, local playlists.
- Local playback: FLAC, ALAC, WAV, AIFF (lossless), MP3, Ogg Vorbis (lossy); more only if a good pure-Go decoder exists. Gapless. Queue.
- Spotify: sign in (the user's own client ID), search, saved albums, liked songs, playlists, album/artist/playlist pages, playback through Soloist with play, pause, seek, next, previous, shuffle, repeat, volume, add to queue.
- Output: device list, device choice, exclusive mode, signal path, Bluetooth codec display, LDAC selection on Linux.
- System: media keys and "now playing" (MPRIS, SMTC, macOS Now Playing), native menu bar on macOS, light and dark.
- Packages: `.deb`, `.rpm`, `.AppImage`, `.exe` installer, `.dmg`. Nothing else (no zip, no tar).

Out (do not build): Apple Music, YouTube Music, any unofficial Spotify access (librespot, stream grabbing, DRM removal), bundling or downloading Soloist for the user, a mixed Spotify + local queue, crossfade, equalizer, lyrics, podcasts, accounts, telemetry, ads, payments, donations.

## 3. Rules from Spotify that shape the product

Swara follows Spotify's Developer Terms, Developer Policy and Design Guidelines. Read them before touching Spotify code or UI: <https://developer.spotify.com/policy>, <https://developer.spotify.com/terms>, <https://developer.spotify.com/documentation/design>.

- **Bring your own key.** Every user registers their own Spotify app (client ID) and downloads Soloist themselves. Swara never ships a client ID, a secret, or the Soloist binary. Soloist builds expire after 90 days (exit code 10): say so in the UI before it happens.
- **Premium.** Spotify playback is for Premium accounts. A free account gets a clear message, not a workaround.
- **Never mix (III.5, III.7).** A queue is all local or all Spotify. Starting one source stops the other. No crossfade, overlap or automatic hand-over between the two. Search shows results per source in separate sections; Spotify data is never merged into local items.
- **No transfer, no analysis (III.9, III.13).** Do not copy Spotify metadata into the local library, do not match local files against Spotify, do not store listening history.
- **Cache little.** Spotify metadata and images are held in memory for the session only. Nothing from Spotify is written to disk except the user's own tokens (OS keychain) and settings.
- **Attribution.** Spotify content carries Spotify's mark and a link back to Spotify, as the Design Guidelines require. Artwork is shown unaltered: no cropping, no overlays on it, no blur or tint derived from it for Spotify content. (Local artwork may be used freely.)
- **Do not look like Spotify (VI.4).** No green-on-black, no Spotify layout or typography.
- **Not commercial.** No price, no ads, no sponsorship or donation prompts in the app.

## 4. Architecture

```mermaid
flowchart LR
  UI["Svelte UI in the system webview"] <-- "Wails calls and events" --> APP["internal/app (services, player coordinator, settings)"]
  APP --> LIB["internal/library (SQLite index, tags, artwork)"]
  APP --> AUD["internal/audio (decoders, gapless engine, OS outputs)"]
  APP --> SPO["internal/spotify (Web API, OAuth, Soloist manager)"]
  APP --> BT["internal/bluetooth (codec info, LDAC)"]
  APP --> MK["internal/mediakeys (MPRIS, SMTC, Now Playing)"]
  AUD --> DEV["Audio device (PipeWire, WASAPI, Core Audio)"]
  SPO -- "WebSocket on 127.0.0.1" --> SOL["Soloist (the user's own copy)"]
  SOL --> DEV
  SPO -- "HTTPS" --> API["Spotify Web API"]
```

- `internal/core` holds the shared types (`types.go`). Their JSON names are the contract with the frontend. Change them only through the orchestrator.
- Every package under `internal/` except `app` depends only on `core` and third-party modules, never on each other and never on Wails. `internal/app` is the only place that knows Wails and wires the rest.
- One player coordinator in `internal/app` owns "what is playing": it talks to the local engine or to Soloist, never both at once, and publishes one `core.PlaybackState`.
- No polling loops while idle. Position is sent as (`positionMs`, `positionAt`) on change and the UI extrapolates.

## 5. Who owns what

| Area | Paths | Notes |
|---|---|---|
| Shell | `main.go`, `Taskfile.yml`, `build/**`, `.github/**`, `README.md`, `LICENSE`, `.gitignore` | window, menus, packaging, CI, release |
| Audio | `internal/audio/**` | decoders, engine, outputs, device list |
| Library | `internal/library/**` | index, scan, tags, artwork, playlists |
| Spotify | `internal/spotify/**`, `docs/spotify.md` | Web API, OAuth, Soloist, compliance notes |
| System | `internal/bluetooth/**`, `internal/mediakeys/**` | codec info and LDAC, media keys |
| Frontend | `frontend/**` (not `frontend/bindings`), `docs/design.md` | design system, every screen, mock backend |
| Integration | `internal/app/**`, `frontend/src/lib/api/wails.ts` | second wave |
| Orchestrator | `internal/core/**`, `docs/SPEC.md`, `AGENTS.md`, `scripts/**`, `go.mod`, `go.sum` | ask before changing |

## 6. Services the frontend calls

Bound by `internal/app` (second wave). The frontend codes against the same shapes through `frontend/src/lib/api/` with a mock implementation. Types are those in `internal/core/types.go`.

**PlayerService**: `State() PlaybackState`, `Queue() Queue`, `Play(PlayRequest)`, `Pause()`, `Resume()`, `TogglePlay()`, `Next()`, `Previous()`, `Seek(positionMs)`, `SetVolume(0..1)`, `SetMuted(bool)`, `SetShuffle(bool)`, `SetRepeat(RepeatMode)`, `EnqueueNext(trackIDs)`, `EnqueueLast(trackIDs)`, `RemoveFromQueue(uid)`, `MoveInQueue(uid, toIndex)`, `ClearQueue()`. Events `player:state`, `player:queue`.

**LibraryService** (local): `Folders() []Folder`, `AddFolder() (Folder, error)` (native folder dialog; empty path = cancelled), `RemoveFolder(path)`, `Rescan()`, `ScanStatus() ScanStatus`, `Stats() LibraryStats`, `Albums(ListQuery) AlbumPage`, `Album(id) Album`, `Artists(ListQuery) ArtistPage`, `Artist(id) Artist`, `Tracks(ListQuery) TrackPage`, `RecentlyAdded(limit) []Album`, `Search(text, limit) SearchResults`, `Playlists() []Playlist`, `Playlist(id) Playlist`, `CreatePlaylist(name) Playlist`, `RenamePlaylist(id, name)`, `DeletePlaylist(id)`, `AddToPlaylist(id, trackIDs)`, `RemoveFromPlaylist(id, positions)`, `MovePlaylistTrack(id, from, to)`. Events `library:scan`, `library:changed`.

**SpotifyService**: `Status() SpotifyStatus`, `Configure(SpotifyConfig) SpotifyStatus`, `PickSoloist() string` (native file dialog), `Login()` (opens the system browser), `Logout()`, `Search(text, limit) SearchResults`, `SavedAlbums(offset, limit) AlbumPage`, `SavedTracks(offset, limit) TrackPage`, `Playlists(offset, limit) PlaylistPage`, `Playlist(id, offset, limit) Playlist`, `Album(id) Album`, `Artist(id) Artist`. Event `spotify:status`.

**OutputService**: `Devices() []OutputDevice`, `SetDevice(id)`, `SetBluetoothCodec(deviceID, codecID)`, `SetLdacQuality(deviceID, quality)`. Event `output:changed`.

**SettingsService**: `Get() Settings`, `Update(Settings) Settings`. Event `settings:changed`.

**AppService**: `Info() AppInfo`, `OpenURL(url)`, and on Windows and Linux `WindowMinimise()`, `WindowToggleMaximise()`, `WindowClose()`.

Local artwork is served by the app's asset handler at `/artwork/<key>?s=<pixels>` (resized, cached on disk, long cache headers). Spotify artwork is loaded straight from Spotify's image URLs.

## 7. Interface

- Follows the HIG: <https://developer.apple.com/design/human-interface-guidelines>. Each page is readable as JSON at `https://developer.apple.com/tutorials/data/design/human-interface-guidelines/<page>.json` (for example `sidebars`, `toolbars`, `materials`, `typography`, `color`, `dark-mode`, `layout`, `motion`, `accessibility`, `playing-audio`, `lists-and-tables`, `search-fields`, `sliders`, `buttons`, `menus`, `the-menu-bar`, `context-menus`, `popovers`, `settings`, `windows`, `split-views`, `designing-for-macos`, `onboarding`, `feedback`, `loading`).
- Window: sidebar (source list) + content + a playback bar. The native title bar is hidden; the app draws a unified toolbar with drag regions.
  - macOS: inset traffic lights (leave room at the top left), translucent sidebar over the native window material.
  - Windows and Linux: the app draws its own window buttons at the top right and calls `AppService.Window*`.
- System font only (`system-ui`), so each OS gets its own: no bundled fonts. Icons from one open-licence set (SF Symbols may not be shipped).
- Light and dark, following the system, with an override in Settings. Honour reduced motion, increased contrast and keyboard-only use. Every control has an accessible name.
- Motion follows the `smooth-animation` skill (interruptible springs that keep their velocity).

## 8. Performance budget (measured, not assumed)

| What | Target on the reference laptop (i7 Raptor Lake, 2560x1440 at 100 Hz) |
|---|---|
| Launch to first usable frame | under 1 s |
| Idle, paused | 0 wake-ups from Swara's own timers; CPU about 0% |
| Playing local FLAC 24/96 | under 2% of one core in the Go process |
| Go process memory with 20 000 tracks indexed | under 120 MB |
| Scan | over 400 files per second on an SSD (tags only) |
| Local search over 20 000 tracks | under 30 ms |
| Scrolling a 20 000 row list | no frame over 20 ms; 95% of frames within 10 ms |
| Installer size | under 25 MB |

Lists are virtualised and paged. Artwork is requested at the size it is shown. Animations touch only `transform` and `opacity`.

## 9. Quality rules

- Tests live next to the code. Audio must have a bit-exactness test (decoded source equals what the output received). Spotify code is tested against local fake servers (Web API and Soloist WebSocket), never against Spotify from tests.
- Each package builds for `linux`, `windows` and `darwin`. Platform code sits behind build tags with a working or clearly-reporting fallback on the other systems.
- Errors are returned and wrapped, never swallowed; nothing panics outside `main`. Logging goes through `log/slog`.
- Dependencies: MIT, BSD, Apache-2.0, ISC, MPL-2.0 or Unlicense only. Prefer pure Go. Windows must build with `CGO_ENABLED=0`.
