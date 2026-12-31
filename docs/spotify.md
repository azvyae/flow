# Spotify in Flow

How Flow connects to Spotify, what the user has to set up, which rules of Spotify apply and how Flow keeps them. The code is in `internal/spotify`.

Everything here was read from Spotify's public documentation on **31 December 2026**. The Developer Terms read were "Last Updated: December 8, 2026"; the Developer Policy read is the one "Effective as of 7 January, 2027". Statements that the documentation does not make are collected in [section 7](#7-not-verified), each with the sentence Flow relies on instead.

Sources:

- Soloist: <https://developer.spotify.com/documentation/soloist> and its pages (overview, getting started, authentication, audio output, features, basic integration, downloads and updates, changelog, command line, WebSocket API, `soloist ctl`), <https://github.com/spotify/soloist>, <https://developer.spotify.com/blog/2026-08-13-introducing-spotify-soloist>
- Web API, Personal tier: <https://developer.spotify.com/personal/documentation/web-api> (concepts: access tiers, apps, authorization, PKCE flow, redirect URIs, refresh tokens, scopes, quotas and rate limits, user management, API calls, playlists; changelogs February to December 2026) and its OpenAPI description <https://developer.spotify.com/reference/web-api/open-api-schema-personal.yaml>
- Rules: <https://developer.spotify.com/policy>, <https://developer.spotify.com/terms>, <https://developer.spotify.com/documentation/design>

## 1. What Flow uses, in one picture

```mermaid
flowchart LR
  UI["Flow interface"] --> SVC["internal/spotify Service"]
  SVC --> API["Client (Web API)"]
  SVC --> PLY["Player"]
  SVC --> MGR["Soloist supervisor"]
  PLY -- "commands and events, JSON over WebSocket on 127.0.0.1" --> SOL["Soloist, the user's own copy, child process of Flow"]
  PLY -- "only what the socket cannot do" --> API
  MGR -- "starts, watches, stops" --> SOL
  API -- "HTTPS, user's token" --> WEB["api.spotify.com"]
  SOL -- "Spotify Connect, audio streams" --> SPO["Spotify"]
  SOL --> DEV["Audio device"]
  KEY["OS keychain"] <-- "token only" --> SVC
```

- **Soloist** is Spotify's official headless player ("a headless Spotify client", released August 2026, desktop builds October 2026). It is the only thing that touches Spotify audio. Flow never sees a stream.
- **The Web API** gives Flow the lists to show: search, saved albums, Liked Songs, playlists, album and artist pages.
- Flow ships **no client ID, no client secret, no Soloist binary and no Soloist API key**, and downloads none of them. Each user brings their own.

- **Who plays** is the user's choice (`core.Settings.SpotifyPlayer`): Soloist, or the user's own installed Spotify app, which Flow then controls like a remote ([section 3.6](#36-the-spotify-app-as-the-player)). Undecided means Soloist when one is set up, else the Spotify app.

### Why two players

Since December 2026 Spotify's servers send Soloist Ogg Vorbis at **160 kbps** only, whatever the account and the quality setting: <https://github.com/spotify/soloist/issues/3>. Users report it there for Linux, macOS and Windows, with the Spotify app on the same computer and account getting 320 kbps or lossless, and it was reproduced for Flow with Soloist 2.1.1.26 on a Premium account. Editing Soloist's settings file does not help and Flow does not do it. Flow keeps showing the tier Soloist reports. The Spotify app is the way to Spotify's better qualities and to downloads until Spotify changes this.

## 2. What the user has to do

With the Spotify app as the player only steps 1, 2, 3 and 8 apply, plus: install the Spotify app and sign in there with the same account (`appFound`). Sound quality and downloads are chosen in the Spotify app.

The interface can show these steps as they are. The right column says which field of `core.SpotifyStatus` tells that a step is done.

| # | Step | Done when |
|---|---|---|
| 1 | Have **Spotify Premium** and sign in at <https://developer.spotify.com/dashboard> with that Spotify account. | |
| 2 | In the Dashboard choose **Create app**. Enter any app name that does not contain "Spotify" (for example "My Flow") and a description. Under **Redirect URIs** add exactly `http://127.0.0.1:19836/callback`. Accept the Developer Terms and Design Guidelines and choose **Save**. | |
| 3 | Copy the **Client ID** from the app's page into Flow. Never the client secret: Flow does not use one. | `configured` |
| 4 | Open **Spotify Soloist API Key** at <https://developer.spotify.com/dashboard/soloist>, accept the Spotify Terms and Conditions of Use if asked, and generate an API key. Keep it private. | |
| 5 | Download Soloist for your system from <https://developer.spotify.com/documentation/soloist/reference/downloads-and-updates> and extract it. | |
| 6 | Save the key in Soloist: open a terminal in the extracted folder and run `./soloist setup-api-key` (Windows PowerShell: `.\soloist.exe setup-api-key`), paste the key, press Enter. Flow can do this step instead: it passes a key the user types to that same command. | |
| 7 | In Flow choose the Soloist file (or its folder). Flow shows its version and the date it stops working. | `soloistFound`, `soloistVersion`, `soloistExpiresAt` |
| 8 | Choose **Sign in**. The browser opens Spotify's page; agree; come back to Flow. | `loggedIn`, `user` |
| 9 | Once: open the Spotify app on a phone or computer on the same network, open the device picker and choose the device named like in Flow's settings ("Flow" by default). | `soloistRunning`, then `deviceLoggedIn` |

After that Flow starts and stops Soloist by itself, and the device restores its session on every start.

Things the interface must tell the user:

- **Every 90 days** Soloist has to be replaced: a build stops working 90 days after its build date. Show `soloistExpiresAt` and warn before it (the spec asks for this). When it has happened, `error` says so and the fix is step 5 and 7 again.
- **Every 180 days** the sign-in has to be repeated (step 8): Spotify's refresh tokens last six months from the approval, and refreshing does not extend them. `Service.Detail().RefreshExpiresAt` has the date.
- **Other people** can use the same client ID only if the owner adds them under **User Management** in the Dashboard (name and the email of their Spotify account), at most five. Otherwise Spotify answers their requests with 403 and Flow reports `not_allowlisted`. They can also make their own client ID.
- **Disconnect** (`Service.Logout`) deletes the token from the keychain, forgets everything loaded from Spotify and stops Soloist. Two things are outside Flow's reach and should be said next to the button: the approval is removed at <https://www.spotify.com/account/apps/>, and the device keeps its Spotify Connect session in Soloist's own data directory until it is paired again (`soloist --device-name NAME --pair`) or that directory is deleted.
- Where Soloist keeps its data (not Flow's): Linux `~/.local/share/soloist`, macOS `~/Library/Application Support/soloist`, Windows `%LOCALAPPDATA%\soloist\data`. It holds the device identity, the saved API key and the session.

The redirect URI comes from Spotify's rules for loopback addresses: HTTP is allowed there, the explicit IP must be used ("`localhost` is not allowed"), and the Dashboard "doesn't accept a loopback address without a port". In a PKCE request "Spotify accepts any port on a loopback address, as long as the path matches a registered loopback URI". Flow listens on port 19836 when it is free, which matches the registered URI exactly, and on any free port otherwise, which that rule allows.

## 3. How Flow talks to Soloist

### 3.1 Start-up

Flow looks for the executable at the configured path (a folder is searched for `soloist` or `soloist.exe`), then on `$PATH`. It runs `soloist --version` to read the version and build date, and refuses to start a build whose 90 days are over. Then it starts:

```
soloist --device-name "Flow" --ws 127.0.0.1:<port>
        [--audio-device <id>] [--exclusive] [--volume-normalization off|quiet|normal|loud]
        [--volume-passthrough] [--initial-volume <0-100>]
        [--data-dir <dir>] [--cache-dir <dir>] [--integrator-name <name>]
```

| Argument | From | Notes |
|---|---|---|
| `--device-name` | `SpotifyConfig.DeviceName`, default "Flow" | "Required. Sets the name that appears in Spotify Connect." |
| `--ws 127.0.0.1:<port>` | always | Loopback only. Flow asks the system for a free port on every start and passes that number. |
| `--audio-device` | `Options.AudioDevice` | PipeWire node name (`node.name`), Core Audio device UID, or WASAPI endpoint ID. PulseAudio cannot select a device. |
| `--exclusive` | `Options.Exclusive` | "Request exclusive access to the output on Windows, macOS, or Linux with PipeWire." On PipeWire it also asks to skip format conversion. |
| `--volume-normalization` | `Options.Normalization` | Soloist saves an explicit choice. `Settings.Normalization` false maps to `off`, true to `normal`. Left out for "auto". |
| `--volume-passthrough` | `Options.VolumePassthrough` | Soloist then reports volume without scaling its output; the application must apply volume and mute itself. Off by default. |
| `--initial-volume` | last volume Soloist reported, else `Options.InitialVolume` | So a restart does not jump back to Soloist's default of 40. |
| `--data-dir`, `--cache-dir` | `Options.DataDir`, `Options.CacheDir` | Empty by default: Soloist's own directories, where the terminal command of step 6 saved the key. |
| `--integrator-name` | `Options.IntegratorName` | Optional. "Identify your integration to help Spotify understand how people use Soloist." Not passed unless the application sets it. |

The API key is never put on the command line ("Command arguments can appear in process listings and logs"). It is saved once with `soloist setup-api-key`, which reads one line from standard input; `Soloist.SetupAPIKey` writes the user's key to that standard input and keeps no copy.

Changing any option restarts Soloist, because it "does not currently read a configuration file".

### 3.2 How the device gets its Spotify session

Not from Flow, and not from the Web API token. "Spotify Soloist does not open a browser or ask for a username and password. It logs in through Spotify Connect": the user selects the device in the Spotify app on the same local network, Soloist "authenticates and stores the session in its data directory", and "on later restarts, Spotify Soloist restores the stored session automatically". The API key is sent by Soloist "during Spotify Connect login to prove that the device is allowed to use Spotify Soloist".

Flow learns the result from the `auth_state` event (`logged_in`). Until then every command that needs a session fails with `ErrDeviceNotLoggedIn`, and the interface shows step 9.

So there are two separate sign-ins, and the interface should treat them as two lights:

```mermaid
sequenceDiagram
  participant U as User
  participant S as Flow
  participant B as Browser
  participant A as accounts.spotify.com
  participant App as Spotify app (phone or desktop)
  participant So as Soloist

  Note over U,A: Web API sign-in (step 8), repeated every 180 days
  U->>S: Sign in
  S->>S: open callback server on 127.0.0.1, make verifier and state
  S->>B: open /authorize?client_id, code_challenge (S256), state, scopes
  B->>A: user agrees
  A->>B: redirect to http://127.0.0.1:port/callback?code&state
  B->>S: callback
  S->>S: check state, then close the callback server
  S->>A: POST /api/token (code, code_verifier, client_id; no secret)
  A->>S: access token (1 hour) and refresh token (180 days)
  S->>S: store both in the OS keychain

  Note over U,So: Device session (step 9), once
  S->>So: start with --device-name and --ws 127.0.0.1:port
  So-->>S: auth_state logged_in false
  U->>App: pick the device in the device picker
  App->>So: Spotify Connect login on the local network
  So-->>S: auth_state logged_in true
```

### 3.3 Supervision

```mermaid
stateDiagram-v2
  [*] --> stopped
  stopped --> starting: signed in and a usable build
  stopped --> not_found: no executable
  stopped --> expired: build date older than 90 days, or exit code 10 from --version
  starting --> running: WebSocket connected
  running --> starting: socket lost, process alive (reconnect)
  starting --> restarting: process ended, or socket unreachable for 20 s
  running --> restarting: process ended
  restarting --> starting: after 1, 2, 4, 8, 16, 30 s
  restarting --> failed: 6 restarts in a row
  starting --> expired: exit code 10
  running --> expired: exit code 10
  starting --> stopped: sign-out, Close, or options changed
  running --> stopped: sign-out, Close, or options changed
  failed --> starting: Retry, or new settings
  expired --> starting: Retry after the user replaced the build
  not_found --> starting: new path
```

- Soloist runs exactly while the user is signed in (a stored token exists). Sign-out stops it.
- It is started in its own process group (Linux, macOS) or job object (Windows). Stopping sends SIGTERM to the group, waits up to 3 s, then SIGKILL to the group; on Windows the job is terminated. Nothing Soloist started is left behind.
- If Flow itself dies without cleaning up: on Linux the kernel sends Soloist SIGTERM (parent death signal), on Windows closing the job handle kills it. macOS has no such mechanism, so there Soloist survives a crash of Flow until it is stopped by hand; the next start then fails with "another Spotify Soloist process already using the data directory" (exit code 1), which the status shows.
- **Exit code 10** is reported as `expired` and never restarted. Other exits are restarted with the back-off above; a run that lasted a minute resets the count. After six failures in a row Flow stops trying and shows Soloist's last lines (for example a missing API key) until the user retries.
- While nothing is wrong there are no timers: the supervisor sleeps on a channel.
- "If the WebSocket server cannot listen on the requested address and port, Spotify Soloist starts without the WebSocket API and logs a warning." Flow cannot use Soloist like that: when the socket stays unreachable for 20 s the process is replaced, on a new port.
- Soloist's own output is kept in memory only (the last 4 KB, to explain a failed start). It is not written to Flow's log, because it can name what is playing.

### 3.4 The WebSocket protocol

`ws://127.0.0.1:<port>`. "All messages are JSON text frames. Every client-to-server message must have `"type": "command"`. Every server-to-client event has a `type` field." On connect Soloist sends `auth_state` and, when a user is logged in, `playback_state`.

Commands Flow sends (one JSON object per frame):

```json
{ "type": "command", "command": "get_auth_state" }
{ "type": "command", "command": "get_state" }
{ "type": "command", "command": "get_queue", "limit": 10 }
{ "type": "command", "command": "play" }
{ "type": "command", "command": "play", "uri": "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M" }
{ "type": "command", "command": "pause" }
{ "type": "command", "command": "skip_next" }
{ "type": "command", "command": "skip_prev" }
{ "type": "command", "command": "seek", "position_ms": 30000 }
{ "type": "command", "command": "set_volume", "volume": 50 }
{ "type": "command", "command": "set_shuffle", "enabled": true }
{ "type": "command", "command": "set_repeat_context", "enabled": true }
{ "type": "command", "command": "set_repeat_track", "enabled": false }
{ "type": "command", "command": "add_to_queue", "uri": "spotify:track:6rqhFgbbKwnb9MLmUQDhG6" }
{ "type": "command", "command": "activate" }
{ "type": "command", "command": "deactivate" }
```

| Command | Fields | Needs a session | Answer |
|---|---|---|---|
| `get_auth_state` | | no | `auth_state` |
| `get_state` | | yes | `playback_state` |
| `get_queue` | optional `limit` (per list; omitted or 0 = all) | yes | `queue_changed` |
| `play` | optional `uri`: "a playable Spotify URI such as a track, album, playlist, or episode" | yes | `command_result` |
| `pause`, `skip_next`, `skip_prev` | | yes | `command_result` |
| `seek` | `position_ms` | yes | `command_result` after the player reported success, else `error` |
| `set_volume` | `volume`, integer 0 to 100 | yes (no, with volume passthrough) | `command_result` |
| `set_shuffle`, `set_repeat_context`, `set_repeat_track` | `enabled` | yes | `command_result` |
| `add_to_queue` | `uri`, a track URI | yes | `command_result` |
| `activate`, `deactivate` | | yes | `command_result` |

Repeat modes are set with two commands in the documented order: off = track false, then context false; all = track false, then context true; one = context false, then track true.

Answers and events:

```json
{ "type": "command_result", "command": "pause" }
{ "type": "error", "message": "command requires authentication" }
{ "type": "auth_state", "logged_in": true, "is_active": true, "device_name": "Kitchen speaker" }
{ "type": "track_changed", "item": { "uri": "spotify:track:2JRo0gjbX4GrCqBYdRohoo", "entity_type": "track", "decorations": {} } }
{ "type": "playback_changed", "status": "paused" }
{ "type": "volume_changed", "volume": 42 }
{ "type": "device_changed", "is_active": true, "device_name": "Kitchen speaker" }
{ "type": "context_changed", "context": { "uri": "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M", "entity_type": "playlist", "decorations": {} } }
{ "type": "options_changed", "options": { "shuffle": false, "repeat": "off", "playback_speed": 1.0, "modes": {} } }
{ "type": "position_sync", "position": { "position_ms": 45000, "timestamp_ms": 1747654321000, "speed": 1.0 } }
```

The full snapshot:

```json
{
  "type": "playback_state",
  "status": "playing",
  "audio_quality": { "tier": "lossless", "source_bit_depth": 24 },
  "item": {
    "uri": "spotify:track:2JRo0gjbX4GrCqBYdRohoo",
    "entity_type": "track",
    "decorations": {
      "identity": { "name": "My Song" },
      "visual_identity": { "cover": [ { "url": "https://i.scdn.co/image/ab67616d00001e02...", "size": "large" } ] },
      "parent": { "entity": { "uri": "spotify:album:4aawyAB9vmqN3uQ7FjRGTy", "entity_type": "album", "decorations": { "identity": { "name": "Album Name" } } } },
      "creators": [ { "entity": { "uri": "spotify:artist:...", "entity_type": "artist", "decorations": { "identity": { "name": "Artist Name" } } } } ],
      "playback": { "duration_ms": 210000, "content_ratings": [] }
    }
  },
  "context": { "uri": "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M", "entity_type": "playlist", "decorations": { "identity": { "name": "Today's Top Hits" } } },
  "position": { "position_ms": 45000, "timestamp_ms": 1747654321000, "speed": 1.0 },
  "volume": 65,
  "is_active": true,
  "options": { "shuffle": false, "repeat": "off", "playback_speed": 1.0, "modes": {} },
  "available_actions": { "pause": {}, "seek": {}, "seek_forward": { "step_ms": 15000 }, "seek_backward": { "step_ms": 15000 } }
}
```

The queue ("up to 10 previous and 10 upcoming entries" in broadcasts; `previous` runs "from most recently played to oldest"):

```json
{
  "type": "queue_changed",
  "previous": [ { "uid": "spotify:track:previous", "source": "context", "item": { "uri": "spotify:track:previous", "entity_type": "track", "decorations": {} } } ],
  "upcoming": [ { "uid": "spotify:track:upcoming", "source": "queue", "item": { "uri": "spotify:track:upcoming", "entity_type": "track", "decorations": { "identity": { "name": "Next Song" } } } } ]
}
```

How Flow maps them to `core.PlaybackState`:

| Soloist | Flow |
|---|---|
| `status` idle, playing, paused, buffering | `stopped`, `playing`, `paused`, `buffering` ("playing" with `speed` 0 is shown as buffering, so the interface does not extrapolate a position that stands still) |
| `position.position_ms`, `position.timestamp_ms` | `positionMs`, `positionAt` |
| `item` | `track`: ID = URI, title = `identity.name`, artists = `creators`, album = `parent`, duration = `playback.duration_ms`, explicit = `content_ratings` contains `explicit`, artwork = largest named cover, link = `https://open.spotify.com/<type>/<id>` |
| `volume` 0 to 100 | `volume` 0 to 1 (`muted` is always false: Soloist has no mute) |
| `options.shuffle`; `options.repeat` off, context, track | `shuffle`; `repeat` off, all, one |
| `available_actions` has `skip_next`, `skip_prev`, `seek` | `canNext`, `canPrevious`, `canSeek` |
| `audio_quality` | `track.format` and `signalPath.source`: `{codec: "spotify", tier, lossless: tier == "lossless", bitDepth: source_bit_depth}`; `signalPath.quality` is `hires` (lossless above 16 bit), `lossless` or `lossy`. Tier `unknown` gives no format. Sample rate and channels are not reported and stay 0. |

`Player.Queue()` returns previous entries oldest first (so the three parts read top to bottom in play order), `editable: false`, and unique `uid`s (Soloist falls back to the item URI as `uid`, so the same track twice would otherwise collide).

**Matching answers to commands.** The protocol has no request ID. Flow therefore sends one command at a time per connection and takes the next `command_result` with the same command name, or the next `error` ("Errors are sent only to the client that sent the invalid message"), as its answer. A query is answered by an event type that is also broadcast; the first one after the command is taken, and for `get_queue` with a limit a list longer than the limit is recognised as a broadcast and skipped. If no answer comes within 5 s (10 s for `seek`), the command fails with `ErrCommandTimeout` and the connection is closed and reopened, because a late answer could otherwise be taken for the next command's.

### 3.5 What is exposed, and what Flow does about it

Spotify says it plainly: the WebSocket API "has no built-in client authentication, authorization, TLS, Origin validation, CSRF protection, browser-facing security controls, or network exposure policy."

What that means while Soloist runs:

- **Any program of any user on this computer** can connect to the port and read what is playing, the queue and the device name, and send every command: play, pause, skip, queue a track, seek, set shuffle and repeat, and **set the volume up to 100**.
- **Any web page open in a browser on this computer** can try the same. Browsers let a page open `ws://127.0.0.1:<port>` and Soloist does not check the `Origin` header, so a page that finds the port can read the playback state and send commands. It cannot be stopped by Flow.
- Not exposed through the socket: the Spotify account's credentials, the Soloist API key ("only used to start the Spotify Soloist daemon"), Flow's Web API token, and audio.

What reduces it (the documentation offers only the first):

- Bound to `127.0.0.1` only ("For local-only integrations, bind it to `127.0.0.1`"), so nothing on the network reaches it.
- A different port on every start, chosen by the system, not the 9090 of the examples. A local program can still find it (process list, port scan); a web page has to scan.
- Soloist, and with it the socket, exists only while the user is signed in.
- Soloist's `ws.addr` and `ws.port` files are not used by Flow.

What remains: on a shared computer, or with a hostile page open, someone else can control playback and see what is playing. The interface should say this once where Spotify is set up. A loud surprise is the worst case; a user who plays through an amplifier without its own volume limit should know.

### 3.6 The Spotify app as the player

`AppPlayer` (`appplayer.go`) has the same methods as `Player`. `SpotifySwitch` in `internal/app` passes calls to the one in effect. A change takes effect at once: the old player is paused first, and Soloist is stopped (it does not run in this mode).

```mermaid
flowchart LR
  SW["SpotifySwitch (internal/app)"] -- "soloist" --> PLY["Player, Soloist"]
  SW -- "app" --> APP["AppPlayer"]
  APP -- "Linux: MPRIS on the session bus" --> SPA["The user's Spotify app"]
  APP -- "all systems: Web API player endpoints with this computer's device_id" --> WEB["api.spotify.com"]
  WEB -- "Spotify Connect" --> SPA
```

| What | Linux | Windows, macOS |
|---|---|---|
| State | MPRIS signals `PropertiesChanged` and `Seeked`; `Position` is read once when the track or the status changes and once a second after a new track. No polling, no Web API. | `GET /me/player` |
| Is it running | `NameOwnerChanged` for `org.mpris.MediaPlayer2.spotify` (the same for snap, deb and flatpak) | process list, only when something is asked or commanded |
| Pause, resume, next, previous, seek, volume, shuffle, repeat | MPRIS | Web API |
| Start a track, album, playlist or artist | Web API until Premium is confirmed (4.3), then MPRIS `OpenUri` | Web API |
| Start at a chosen track, a list, Liked Songs; add to queue; read the queue | Web API | Web API |
| Without internet | `OpenUri` with the chosen track (or the album or playlist when none was chosen), so downloaded music plays. The rest of a list is lost: MPRIS has no way to pass it. | Not possible |

**Reads.** The Web API sends no events. `GET /me/player` is read only while Flow shows Spotify as its source: 0.5 s and 2 s after a command, 0.7 s after the expected end of the track, otherwise every 5 s while playing and every 30 s while paused, and 30 s after an error. A 429 silences it for `Retry-After`, if that is longer. One more read, at most every 30 s, happens when the user starts local music while the Spotify app runs, to pause it if it plays. `GET /me/player/queue` is read once per track while Spotify is the source, a second after the track changed. It also brings the explicit mark and the album and artist IDs, which MPRIS does not have.

**Which device.** `GET /me/player/devices`: type `Computer`, not restricted, not a web player, with this computer's name (letters and digits compared). When no name matches, a computer that is alone in the list is taken, but not in the first seconds after Flow started the app. The ID is kept until the app is closed or a command answers 404, which is retried once with a fresh ID.

**Starting it.** Only when something should play; Flow never quits it. Linux: the `Exec` line of the app's desktop entry (`spotify.desktop`, `spotify_spotify.desktop`, `com.spotify.Client.desktop`), else the `spotify` command, without an activation token, so the window does not take the focus. Windows: `%APPDATA%\Spotify\Spotify.exe` or the Store app's alias with `--minimized`, else the `spotify:` link. macOS: `open -g -j -b com.spotify.client`. Flow then waits up to 25 s for the app and for its entry in the device list. When Flow quits, music that Flow started is paused; music the user started in the Spotify app goes on.

**Never two at once.** Starting local music pauses the app first. Pressing play in the Spotify app stops local music in Flow, on Linux at once. On Windows and macOS Flow does not notice that while its own source is local, because it does not poll then.

**Quality.** The app tells nobody what it streams. The source is shown as codec `spotify` with an empty tier, reason `unknown`, no quality word and never as bit-perfect or lossless.

### 3.7 When Soloist stops by itself

If Soloist stops while it plays and is back within 12 s, Flow continues the same track at the same place: an album or playlist in its context, anything else as a list of the queue. If it stops again within 30 s Flow gives up and says so. The message goes away when Soloist is back or anything plays. What was playing is held in memory for that time only.

## 4. Web API

### 4.1 Calls and scopes

Flow asks for four scopes, each for a reason, and for a fifth only when the Spotify app is the player:

| Scope | Why |
|---|---|
| `user-library-read` | saved albums and Liked Songs |
| `playlist-read-private` | the user's playlists and their items |
| `playlist-read-collaborative` | "Include collaborative playlists when requesting a user's playlists" |
| `user-modify-playback-state` | start playback at a chosen track on the Soloist device, which the socket cannot do, and with it the only documented Premium check (4.3); control the Spotify app |
| `user-read-playback-state` | **only in app mode:** find this computer in the device list, read what plays (Windows, macOS) and the queue |

A sign-in from before app mode was chosen lacks the fifth scope. Flow sees that in the scope stored with the token and sets `needsConsent`; the user signs in once more. Soloist mode never needs it.

Not requested: `user-read-private` and `user-read-email` ("Personal apps never receive this data"), anything that modifies the library or playlists, listening history (`user-top-read`, `user-read-recently-played`), `streaming`.

| Flow call | Request | Scope | Limit on the Personal tier |
|---|---|---|---|
| `Client.Me` | `GET /v1/me` | none | returns `id`, `display_name`, `images`; **no** `product`, `email`, `country` since February 2026 |
| `Client.Search` | `GET /v1/search?q=&type=track,album,artist,playlist&limit=` | none | `limit` 1 to 10 per type (default 5), query at most 250 characters, `offset + limit` at most 1000 |
| `Client.SavedAlbums` | `GET /v1/me/albums?limit=&offset=` | `user-library-read` | `limit` at most 50 |
| `Client.SavedTracks` | `GET /v1/me/tracks?limit=&offset=` | `user-library-read` | `limit` at most 50 |
| `Client.Playlists` | `GET /v1/me/playlists?limit=&offset=` | `playlist-read-private` | `limit` at most 50 |
| `Client.Playlist` | `GET /v1/playlists/{id}`, then `GET /v1/playlists/{id}/items?limit=&offset=` | `playlist-read-private` | `limit` at most 100; "Spotify-owned editorial playlists return `404 Not Found`" for items |
| `Client.Album` | `GET /v1/albums/{id}`, then `GET /v1/albums/{id}/tracks?limit=&offset=` | none | `limit` at most 50 |
| `Client.Artist` | `GET /v1/artists/{id}`, then `GET /v1/artists/{id}/albums?include_groups=album,single&limit=&offset=` | none | `limit` at most 10 (default 5) |
| `Client.StartPlayback` | `PUT /v1/me/player/play` with `{"context_uri", "offset": {"uri"}}` or `{"uris": [...]}` | `user-modify-playback-state` | "This API only works for users who have Spotify Premium." |

Player endpoints used in app mode, all with `device_id` except the reads. All commands are documented as Premium only, answer 204, and "the order of execution is not guaranteed", so Flow sends one after the other:

| Request | Parameters | Scope |
|---|---|---|
| `GET /v1/me/player` | `additional_types=track,episode`; 204 when nothing is active | `user-read-playback-state` |
| `GET /v1/me/player/devices` | | `user-read-playback-state` |
| `GET /v1/me/player/queue` | | `user-read-playback-state` |
| `PUT /v1/me/player/play` | body as above, or none to resume | `user-modify-playback-state` |
| `PUT /v1/me/player/pause` | | `user-modify-playback-state` |
| `POST /v1/me/player/next`, `/previous` | past 3 s "previous" becomes a seek to 0, as in Spotify's apps | `user-modify-playback-state` |
| `PUT /v1/me/player/seek` | `position_ms` | `user-modify-playback-state` |
| `PUT /v1/me/player/volume` | `volume_percent`; at most one request per 0.3 s, the latest value wins | `user-modify-playback-state` |
| `PUT /v1/me/player/shuffle` | `state=true` or `false` | `user-modify-playback-state` |
| `PUT /v1/me/player/repeat` | `state=off`, `context` or `track` | `user-modify-playback-state` |
| `POST /v1/me/player/queue` | `uri` | `user-modify-playback-state` |

The December 2026 changelog changes none of these endpoints.

What the Personal tier does **not** have (removed February 2026 and not restored in December 2026): an artist's top tracks, new releases, browse categories, other users' profiles and playlists, the `product` of the current user, `popularity`, artist `genres` and `followers`. That is why Flow's artist page shows albums only and why `Artist.trackCount` is 0.

How one call from the interface becomes requests:

- A paged call for more than one request's worth is answered with several requests in a row, never in parallel: `SavedTracks(0, 120)` is three requests (50, 50, 20). One call returns at most 200 items.
- `Playlist` uses the rows that already come with `GET /v1/playlists/{id}` and asks `/items` only for more.
- `Album` loads up to 500 tracks; `Artist` loads up to 50 albums and singles (five requests of ten) and reports the full number in `albumCount`.
- Playlist rows keep their positions: row *i* of the answer is position `offset + i`. A row whose content is gone (Spotify returns `null`) stays as an unplayable track with an empty title and the ID `spotify:unavailable:<playlist>:<position>`. A local file inside a Spotify playlist (`spotify:local:...`) is shown with what Spotify returns for it, unplayable and without a link.

Mapping to `core` types: `id` = Spotify URI, `externalUrl` = `external_urls.spotify` (or `https://open.spotify.com/<type>/<id>` derived from the URI), `artworkUrl` = the image whose width is closest to 640 px, `format` = nil, `source` = `spotify`, `playable` = false when Spotify says `is_playable: false` or sends `restrictions`. Titles and names are passed through unchanged.

### 4.2 Tokens, errors, limits

- **Storage.** The token is the only thing from Spotify that Flow writes anywhere: one entry "Flow / spotify-token" in the OS keychain (Secret Service, macOS Keychain, Windows Credential Manager). The desktop app requires a working OS keychain to save the token.
- **Refresh.** Access tokens last one hour. Flow renews one minute before the end, and once after a 401 ("refresh the token ... then retry the request once. If the retry also returns 401, stop retrying"). Concurrent callers share one refresh request. A new refresh token replaces the old one when Spotify sends it.
- **When a refresh fails.** `invalid_grant`: the token is deleted and the user signs in again (`ErrReauthRequired`). `invalid_client`: the token stays, the client ID is wrong (`ErrInvalidClient`). Network errors, 429 and 5xx: the token stays and the next call tries again.
- **429.** Without `reason`: wait the seconds in `Retry-After` (1 s if absent) and retry, at most three times; a wait longer than 10 s is returned as `RateLimitError` instead of blocking the call. With `"reason": "QUOTA_EXCEEDED"`: no retry, and all calls are refused locally until `Retry-After` has passed ("stop sending requests ... and don't retry automatically"); the status says "temporarily unavailable".
- **5xx and network errors** are retried twice for reads only. A playback command is never repeated automatically ("Actions like Skip to Next ... can run twice").
- **Timeouts.** 15 s per request; every call takes a `context.Context` and stops with it.
- **Session cache.** Answers are kept in memory: lists of the user's library for 1 minute, catalogue pages for 30 minutes, searches for 5 minutes, at most 256 entries. After that time Flow asks with `If-None-Match` when Spotify gave an `ETag`. The cache is emptied on sign-out and is gone when Flow exits. Nothing from it reaches disk.
- **No bursts.** At most two requests are in flight; two identical requests share one.
- **403.** "Check settings on https://developer.spotify.com/dashboard, the user may not be registered." is reported as `ErrNotAllowlisted`.

### 4.3 Premium

Spotify's policy allows streaming "only ... to subscribers to the Premium Spotify Service" (Policy IV.1), and Flow's spec says a free account gets a clear message, not a workaround. Two facts make this harder than it sounds:

1. On the Personal tier the Web API no longer says whether an account is Premium (`product` was removed from the profile in February 2026).
2. Soloist itself plays for free accounts: "A Premium account is needed to set up Spotify Soloist, but once it's running both Free and Premium users can connect."

So Flow asks the one interface that does check. "Start/Resume Playback ... only works for users who have Spotify Premium": until Spotify has accepted one such request for the current sign-in, **every new playback is started through the Web API** and aimed at the Soloist device (Flow sends `activate` over the socket first, then the request without `device_id`, which targets "the user's currently active device").

| Answer | Flow |
|---|---|
| 2xx | Premium is confirmed for this sign-in. From then on the socket starts whatever it can. |
| 403 with `reason: PREMIUM_REQUIRED` | `ErrPremiumRequired`. Every playback command except pause is refused from then on, also over the socket, until another account signs in. The status shows "Spotify playback needs Spotify Premium." |
| 403 without a reason | `ErrPlaybackRefused`. The documentation lists the causes: "the account is not Premium, the token is missing `user-modify-playback-state`, or that device does not accept commands". Flow checks the scope itself beforehand, so the interface should word this as "Spotify refused. This usually means the account is not Premium." |
| 404 | The device is not the active one yet; Flow activates again and retries once, then `ErrNoActiveDevice`. |

If a tier returns `product` in the profile, Flow uses it directly.

### 4.4 Who starts what

| Request to `Player.Play` | Before Premium is confirmed | After |
|---|---|---|
| nothing (resume) | socket `play` | socket `play` |
| a track | Web API `uris: [track]` | socket `play` with `uri` |
| an album or playlist, from the start | Web API `context_uri` | socket `play` with `uri` |
| an album or playlist at a chosen track | Web API `context_uri` + `offset.uri` | the same: the socket's `play` has no start position |
| an artist | Web API `context_uri` | the same: the socket's `play` does not list artists as playable |
| Liked Songs (`spotify:collection`) | Web API `uris`: up to 100 liked tracks from the chosen one | the same: Liked Songs has no context URI in either interface |
| pause, next, previous, seek, volume, shuffle, repeat, add to queue | socket | socket |

## 5. Compliance checklist

Section numbers are those of the documents read on 31 December 2026. "UI" marks a rule the interface has to keep; "Coordinator" one for the player coordinator in `internal/app`.

### 5.1 Developer Policy

| Section | Rule | How Flow complies |
|---|---|---|
| I.1.1 | Be transparent; request only the data needed | Four scopes, a fifth only in app mode, each explained in 4.1. No email, no profile data, no listening history. **UI/README:** say what Flow reads and that it stays on the computer. |
| I.1.2 | An easy way to disconnect; delete the user's data within five days | `Service.Logout` deletes the token and all in-memory data at once. **UI:** a Disconnect button with the two notes from section 2. |
| I.1.4 | Protect data | Token in the OS keychain; nothing else stored; no server. |
| II.1 | No implied endorsement | **UI/README:** never "official", "by Spotify" or "partner". |
| II.3 | Do not mislead about artist or creator | Metadata is passed through unchanged. |
| II.4.1 | Attribute Spotify content with the Spotify Marks | **UI:** see 5.3. |
| II.4.2 | Metadata and cover art carry a link back to the item on Spotify | Every track, album, artist and playlist has `externalUrl`. **UI:** show it as a link on every Spotify item. |
| II.4.3 | Metadata and cover art are not a product of their own | They are only shown next to playback and library browsing. |
| II.4.4 | Show classifications; never hide or edit them | `explicit` is passed through, also from Soloist's `content_ratings`. **UI:** show the explicit badge. |
| II.5 | No playback without cover art, metadata and attribution | **UI:** while Spotify plays, the playback bar always shows artwork, title, artist and the Spotify mark. |
| III.3 | No assistant or voice, eye or gesture control of Spotify | **System agent:** media keys and the OS "now playing" controls are buttons; do not add voice control for Spotify. |
| III.5 | Not "integrated with streams or any other content from another service", lyrics included | No lyrics. Local files are not another service's content, and are kept apart: separate queues and search sections. See grey area 3. |
| III.6 | No synchronising recordings with visual media | No visualiser or video for Spotify. |
| III.7 | Do not "segue, mix, re-mix, or overlap any Spotify Content with any other audio content" | **Coordinator:** starting one source stops the other first; no crossfade or hand-over between local and Spotify. Flow does nothing to the audio. Crossfade inside Spotify is Soloist's own feature, set in the user's Spotify settings. |
| III.9 | No transfer of data to another service | Nothing leaves the computer; nothing is copied into the local library. |
| III.10 | Not for businesses | **README:** personal use only. |
| III.11 | Do not "mimic, or replicate or attempt to replace a core user experience of Spotify"; add independent value | **Grey area 1.** |
| III.13 | Do not analyse Spotify content or build listening metrics or profiles | No history, no statistics, no play counts, no matching of local files against Spotify. |
| III.14 | No scraping, no AI training | Only documented endpoints, only on the user's actions. |
| IV.1 | Streaming only for Premium | 4.3. In app mode Spotify's own app does the streaming; Flow still refuses to control it for an account known not to be Premium. |
| IV.2 | No commercial use of a streaming app | **README/UI:** no price, ads, sponsorship or donation prompts. |
| VI.1, VI.2 | Follow the Branding Guidelines; the name must not begin with "Spot" or sound like Spotify | "Flow". **UI:** step 2 tells the user not to put "Spotify" in their app name. |
| VI.4 | Must be "visually distinguishable from the Spotify Service"; no Spotify typeface | **UI:** system font only; no Spotify layout or colour scheme. |
| VII.2 | One client ID per app | Each user makes their own for Flow. **Grey area 2.** |
| VII.4 | Tiers have limits | 4.1 and section 6. |

### 5.2 Developer Terms

| Section | Rule | How Flow complies |
|---|---|---|
| III.1.1 | Licence: "for private personal use by you or your end users", on Approved Devices (computers, phones and similar) | Desktop only, personal use. |
| IV.2.1.2 | Do not modify, reverse-engineer or decompile the Spotify Platform. "You may adjust the size of metadata or cover art as necessary" | Soloist and the Spotify app run as Spotify ships them. Flow speaks to them only through documented interfaces (WebSocket API, Web API, and MPRIS, the desktop's public media player interface) and changes none of their files. Artwork may be scaled, nothing else. |
| IV.2.1.3 | Do not distribute the Spotify Platform | Flow neither bundles nor downloads Soloist ("Do not redistribute Spotify Soloist archives or binaries directly. Link users to the official Downloads and updates page instead."). It links to that page, and unpacks the archive the user downloaded there. |
| IV.2.2.3 | No stream ripping, no permanent copies | Flow has no access to audio. |
| IV.2.4.2 | No "excessive service calls" | Requests only on user actions, session cache, conditional requests, no pre-loading. The one thing read repeatedly is the playback state in app mode on Windows and macOS, at the slow pace of 3.6 and only while Spotify is Flow's source. |
| IV.2.4.3 | Credentials only through Spotify's own means | Sign-in happens on Spotify's page in the system browser; Flow never sees a password. The device session is made by the Spotify app. |
| IV.2.5 | No transfer of Spotify content to third parties | None; no telemetry. |
| IV.2.7.3 | No confusion about being an official product | See VI.4 above. |
| IV.3.1.1 | No "persistent copies"; no databases of Spotify content | Nothing from Spotify is written to disk: not by the client, not by the cache, not in logs. |
| IV.3.2 | Local caching only "temporary caching of metadata and cover art" | The session cache of 4.2. **UI:** Spotify images are loaded from Spotify's URLs and must not be written to Flow's artwork cache on disk. |
| IV.4 | AI coding tools may be given Documentation, Sample Materials and APIs only, never other Spotify Content | This package was written with such a tool. It was given Spotify's documentation pages and the OpenAPI description, nothing else. No request was made to Spotify's API. Every track, album and artist in the tests is invented. |
| V.3 | Request only the data needed | 4.1. |
| V.8 | Disconnect and deletion | As I.1.2. |
| V.10 | Security of stored data | Keychain. |
| V.11 | An end user agreement with five minimum terms (no warranties on Spotify's behalf, no modifying or reverse-engineering the Spotify Platform, the developer is responsible, Spotify is a third-party beneficiary) | **Outside this package: Shell/README.** See grey area 2. |
| V.12 | A privacy policy shown before use | **Outside this package: Shell/README.** A short, true one fits: Flow has no server; the token stays in the keychain; nothing is collected. |
| VI.1.2, VI.1.3 | A client ID belongs to one app and is not disclosed to others | Flow ships none and the user's own stays on their computer (in Flow's settings; it is not a secret, but Flow does not send it anywhere but Spotify). |
| VI.1.4 | Keep Security Codes confidential | The Soloist API key is written straight to Soloist's standard input and not kept, logged or put on a command line. |
| VI.4 | Do not interfere with Spotify's monitoring | Soloist runs unmodified; `--integrator-name` can identify Flow if the application sets it. |
| IX.7 | Do not suggest a partnership | As II.1. |

### 5.3 Design and Branding Guidelines, for the interface

The guidelines have no section numbers; the headings are given instead. These are requirements, quoted or closely paraphrased.

**Attribution**

- "If you use any Spotify metadata (including artist, album and track names, album artwork, and audio playback) it must always be accompanied by the Spotify brand."
- "You must always attribute content from Spotify with the logo." Use the **full logo** (icon and wordmark). The icon alone only "if you do not have enough room for the full logo or in cases when the Spotify brand has already been established"; the wordmark never without the icon.
- In practice: the Spotify section of the sidebar, every Spotify page header, every shelf or list of Spotify items, and the playback bar while Spotify plays, each carry the logo (or, where space is short and the logo is already on screen, the icon).

**Using our logo**

- Minimum size: full logo **70 px** wide, icon **21 px**.
- Exclusion zone: half the icon's height, free on all sides.
- Colour: the green logo "should only be used on a black or white background"; on anything else use the monochrome logo, black on light backgrounds, white on dark ones. In Flow's translucent or tinted surfaces that means monochrome.
- Do not rotate, stretch, recolour or fill it, use it in a sentence or as a letter, build shapes from it, or place it on a busy or low-contrast area.
- Use only the files from <https://developer.spotify.com/documentation/design> ("Download Full Logo", "Download Icon").
- "Don't use the Spotify brand together with any other brand": never put the Spotify logo next to Flow's own mark as a pair.

**Using our content: artwork**

- "You may only use the artwork provided by Spotify."
- "Artwork must be kept in its original form. Don't animate or distort it in any way. This includes applying overlays and blurring."
- "Don't crop the artwork in any way." Show the whole square image; fit it, do not fill and cut.
- "Don't overlay images or text on top of the artwork. Don't cover the artwork with playback controls." No play button, badge, progress, gradient or tint on a Spotify cover. Hover controls go beside or below it.
- "Don't place your brand or logo on top of album artwork." Also not the Spotify logo: "Place the logo over artwork" is listed under don't.
- **Corner radius: 4 px on small and medium devices, 8 px on large devices.** These are the only rounding values; no circles, no squircles for Spotify covers. For a desktop window use 4 px for list rows and small tiles and 8 px for large artwork such as a page header.
- "If screen real estate is limited, it's OK to not include any album artwork."
- The guidelines allow one thing Flow's spec does not: in playing views, "Extract artwork color for background ... If not possible, use Spotify color #191414". The spec forbids a tint derived from Spotify artwork; the stricter rule stands.

**Using our content: metadata**

- "Track, artist, playlist, and album titles must always be presented with the metadata provided by Spotify." "Don't manipulate any content or metadata." No re-casing, no cleaning up, no merging with local tags.
- It "must always be legible". Truncation is allowed, but "the user should always be able to view the entire metadata" (tooltip or expanding).
- Layouts should fit: playlist or album name 25 characters, artist name 18, track name 23.

**Browsing Spotify content**

- "Spotify content should never be seated next to content from similar services." "Dedicate the full row (shelf) in the view to Spotify content." Spotify and local items never share a row, grid or list; search shows them in separate sections.
- "Never show more than 20 items in a content set. At the end of each content set, a link to the Spotify app should allow listeners to keep exploring the category." Apply this to every shelf and to search sections (which hold at most 10 anyway). See grey area 4 for full library lists.
- "Use Spotify's logo or icon to attribute content."

**Linking to Spotify**

- "If you use any Spotify metadata ... it must always link back to the Spotify Service." Each item's `externalUrl` is that link.
- Wording: when the Spotify app is installed use "OPEN SPOTIFY", "PLAY ON SPOTIFY" or "LISTEN ON SPOTIFY"; when it is not, "GET SPOTIFY FREE". See grey area 5.
- The link opens through `AppService.OpenURL`; a Spotify URL "opens the Spotify app if it's installed, and otherwise opens in the Spotify web player".

**Playing views**

- Logo or icon, artwork and metadata rules as above, and a link to Spotify, in every view that shows what is playing: the bar, a full-screen view, notifications.
- Controls must reflect what is allowed: use `canNext`, `canPrevious`, `canSeek` (and `Player.Detail().Actions`) to disable or hide controls; where seeking is not available "there should be no indication that the user can seek". See grey area 6.
- A podcast episode can end up playing when the user sends one to the device from the Spotify app. Episodes need "the option to seek 15 seconds forward or backwards"; Soloist advertises `seek_forward` and `seek_backward` in `available_actions`.
- Liking: Flow has no like button. If one is added it must write to Spotify ("must not be saved by the partner"), use the + icon from the guidelines and the texts "Added to Liked Songs" and "Removed from Liked Songs", and needs the `user-library-modify` scope.

**Showing entities**

- Explicit content: show a badge where `explicit` is true. For users in South Korea a badge is mandatory "next to the title of any explicit track".

**Logo and naming restrictions, fonts, colours**

- The app name "should not include 'Spotify' or be similar to 'Spotify' in sound or spelling"; "suggesting to users that it is 'for Spotify' is acceptable". Flow's logo must not resemble Spotify's ("Spotify Green, the circle, and the waves").
- Font: "the default sans-serif font for the platform", which is what the spec requires anyway.
- Spotify Green belongs to Spotify's marks; do not use it as an accent for Spotify sections.

Accessibility guidelines also exist at <https://developer.spotify.com/personal/documentation/accessibility>; the interface agents should read them together with the HIG.

### 5.4 Grey areas, stated plainly

1. **Policy III.11.** Flow shows a user's Spotify library and plays it, which is what Spotify's own apps do. The rule asks for "independent value or functionality that improves users' interactions with Spotify" and for permission otherwise. Flow's case is that Spotify is one source inside a player for local lossless files, that the signal path display and device handling are not in Spotify's apps, that playback is done by Spotify's own client, and that Flow deliberately leaves out home, recommendations, lyrics, podcasts, social features and library editing. Whether that is enough is Spotify's call; nothing in the documentation settles it. The blog post of 8 December 2026 calls Soloist "an official way to build with Spotify playback" for personal use, which points the same way but is not a permission.
2. **Who the developer is.** The Personal tier is described as "Build for yourself and a few friends" and "for personal, non-commercial use". Flow is distributed software in which every user registers their own app; each user is then the developer of their own instance, bound by the Developer Terms they accepted in step 2, with Flow's authors bound by nothing but the fact that they wrote a tool. The Terms were not written with that split in mind: V.11 and V.12 (end user agreement, privacy policy) address a developer with end users, and VI.1.2 speaks of the client ID being "embedded in your SDA". Flow follows the cautious reading: it ships no client ID, tells the user in step 2 that they are agreeing to Spotify's terms themselves, and should carry a short licence notice and privacy statement with the V.11 terms. A question of this kind about guided Soloist set-up is open and unanswered on Soloist's issue tracker (issue 29).
3. **Policy III.5 and local files.** "Content from another service" is read as another streaming service. The user's own files are not a service. Flow still keeps the two apart everywhere, which is also what the Browsing guideline asks.
4. **"Never show more than 20 items in a content set."** The sentence is in a section about shelves of recommended content. A user's own saved albums, Liked Songs or a playlist's tracks are lists, not recommended content sets, and Flow shows them in full, paged. If Spotify reads the rule as applying to every list, those pages would need a cut at 20 with an "Open Spotify" link.
5. **Link wording.** The guideline distinguishes whether the Spotify app is installed. Flow cannot know that reliably on every system. Use "Open Spotify" or "Listen on Spotify": the link opens the app when it is there and the web player when not.
6. **Controls in playing views.** The guideline recommends "no play controls other than play/pause", because of the restrictions of free accounts. Flow plays for Premium accounts only and shows next, previous and seek, enabled from `available_actions`.
7. **Controls before the Premium check.** Flow confirms Premium on the first playback it starts. If someone sends music to the device from the Spotify app before that, Flow's pause, next and seek already work, for any account, because Soloist accepts them. Starting playback from Flow does not.
8. **Policy II.5 when the window is hidden.** Playback continues while Flow's window is closed to the background; cover art and metadata are then visible only in the system's media controls.
9. **Passing the API key through Flow.** The key "is for the person who generated it" and must not be embedded "in distributed scripts". Flow embeds none; it offers to hand the user's own key to the user's own Soloist through the documented standard-input route and forgets it. Users who prefer can do step 6 in a terminal and never show Flow the key.

## 6. Limits

| What | Limit | Source |
|---|---|---|
| Soloist build lifetime | 90 days from the build date, then exit code 10 | Soloist overview, "Build lifetime" |
| Soloist exit codes | 0 success or normal shutdown; 1 general failure (bad arguments, missing options, unwritable directories, "another Spotify Soloist process already using the data directory", start-up failure); 10 build expired | Command line, "Exit codes" |
| Soloist platforms | Linux x86_64, ARMv8, ARMv7 (PipeWire, or PulseAudio without device selection and exclusive mode); macOS 13 or newer on Apple Silicon only; Windows x86_64 only | Getting started |
| Soloist set-up | The account that creates the API key needs Premium | Soloist landing page |
| Soloist audio | No internal resampling; 32-bit float PCM to PipeWire, PulseAudio and Core Audio; lossless "up to 24-bit/44.1 kHz" | Audio output; README |
| Soloist queue | Broadcasts: 10 previous and 10 upcoming. `get_queue`: all available (the blog names up to 80 upcoming) | WebSocket API; blog |
| Soloist default volume | 40 | Command line |
| Users per client ID | The owner plus five others added under User Management | Access tiers; User management |
| Owner | "The app owner needs Spotify Premium"; "Your account needs Spotify Premium to use the Web API" | Access tiers; Apps |
| Apps per developer account | 25 | Apps |
| Search | 10 results per type, query 250 characters, `offset + limit` at most 1000 | OpenAPI description |
| Page sizes | 50 (saved albums, saved tracks, playlists, album tracks), 100 (playlist items), 10 (artist albums) | OpenAPI description |
| Quota | Per developer account, shared by all its Personal apps; buckets and numbers "are not published and are subject to change"; 429 with `reason: QUOTA_EXCEEDED` and `Retry-After` | Quotas and rate limits |
| Rate limit | 429 without `reason`, with `Retry-After` in seconds; "a sudden burst of requests can be rate limited even when your app's overall traffic is low" | Quotas and rate limits |
| Access token | 1 hour | Access token |
| Refresh token | 180 days from the user's approval; not extended by use | Refresh tokens |
| Unused access | Spotify "may suspend or end ... individual permissions that your SDA has not used or accessed within a 90-day period" | Developer Terms IX.8.5 |
| Flow: Soloist command timeout | 5 s, `seek` 10 s | this package |
| Flow: restart back-off | 1, 2, 4, 8, 16, 30 s; gives up after 6 in a row | this package |
| Flow: Web API timeout | 15 s per request; 6 s for a start on Linux in app mode, then MPRIS | this package |
| Flow: sign-in window | 5 minutes, then the callback server closes | this package |

Known problems reported by users on Soloist's issue tracker that the interface may meet (not documentation): queue entries can arrive without names and be completed by a later event (issue 38); Soloist wakes up about 100 times per second even when idle (issue 56), which is outside Flow's "no wake-ups" budget because it is not Flow's process.

## 7. Not verified

Nothing in this package was run against Spotify: this machine has no Spotify credentials and no copy of Soloist, by design. Everything was tested against local fakes written from the documentation. The points below are where the documentation says nothing, or says less than the code needs.

| # | What the code assumes | The sentence it relies on |
|---|---|---|
| 1 | The layout of `soloist --version`. Flow looks for a version number and a build time as ISO 8601, Unix seconds or `YYYYMMDD`, and shows "unknown" otherwise. | "The output includes the Spotify Soloist version, build timestamp, build identifiers, platform, and architecture." The layout itself is only known from users' bug reports (`2.1.1.4 build 1797897691 (20261222) (gf827bc67b2)`). If the build time is not recognised, `soloistExpiresAt` is 0 and expiry is noticed only through exit code 10. |
| 2 | Soloist answers the commands of one connection in the order they were sent. | Not stated. "Accepted control commands return" `command_result` with the command name; "Errors are sent only to the client that sent the invalid message." |
| 3 | The first `playback_state`, `queue_changed` or `auth_state` after a query is its answer. | "Query commands return their corresponding event payload and do not send `command_result`." A broadcast of the same type arriving first is indistinguishable; it is still current state, and the real answer follows as an event. |
| 4 | The Web API's "Start/Resume Playback" without `device_id` reaches the Soloist device after the socket's `activate`. | "`activate`: Make Spotify Soloist the active Spotify Connect device." and "If not supplied, the user's currently active device is the target." Nobody documents the two together, or how fast Spotify's servers see the activation. Flow waits for Soloist's own `is_active` and retries a 404 once. |
| 5 | A free account gets 403 with `reason: PREMIUM_REQUIRED` from that request. | "A `403` means the account is not Premium, the token is missing `user-modify-playback-state`, or that device does not accept commands." and "Some error responses include a `reason` field". The value `PREMIUM_REQUIRED` is not in the Personal tier's pages; without it Flow reports `ErrPlaybackRefused`. |
| 6 | The Soloist session and the Web API sign-in belong to the same Spotify account. | Nothing connects them: whoever picks the device in a Spotify app becomes its user, and `auth_state` carries no account. If they differ, playback started from Flow fails with `ErrNoActiveDevice`. |
| 7 | `play` with a `uri` works when Soloist is not the active device, after `activate`. | "`play`: Resume playback or start playing a playable Spotify URI." Whether activation is needed first is not stated; Flow always activates first. |
| 8 | An artist URI is a valid `context_uri`, without offset. | "Valid contexts are albums, artists & playlists." and "offset ... Only available when context_uri corresponds to an album or playlist object". |
| 9 | `uris` accepts 100 track URIs. | "A JSON array of the Spotify track URIs to play." No maximum is given. |
| 10 | Liked Songs cannot be started as a context. | Neither interface documents a URI for it. A user report (issue 55) says Soloist fails on `spotify:user:<id>:collection`. Flow sends the tracks instead, at most 100, so "Liked Songs" playback ends after those. |
| 11 | The largest of Soloist's cover sizes is the one nearest 640 px. | "Current sizes are `small`, `default`, `large`, and `xlarge`." Pixel sizes are not given. |
| 12 | Spotify lossless is 44.1 kHz. Flow reports sample rate 0 (unknown) and leaves it to the coordinator. | README: "Lossless audio: up to 24-bit/44.1 kHz". `audio_quality` has no sample rate. |
| 13 | The 403 for an account that is not on the user list is recognised by the words "may not be registered". | The User management page shows that plain-text body. The API calls page warns that message texts can change; then the error is a plain 403. |
| 14 | Without `additional_types`, playlist rows that are episodes still decode like tracks. | "Valid types are: `track` and `episode`" and the parameter "might be deprecated in the future". Flow reads `name`, `uri`, `duration_ms`, `show` and `images` if they are there. |
| 15 | `GET /v1/playlists/{id}` carries the first page of rows in `items`. | "The items of the playlist, when accessible. Omitted for Spotify-owned editorial playlists." If they are missing Flow asks `/items`. |
| 16 | Soloist exits with code 1 when no API key is saved. | "Soloist requires a device name and an API key to start." and exit code 1 for "missing required options". Flow shows Soloist's own last lines, whatever they are. |
| 17 | Windows and macOS behaviour of the process handling. | Built and vetted for both (`GOOS=windows`, `GOOS=darwin`), not run: the job object, the hidden console window and the missing parent-death signal on macOS have only been read, not exercised. |
| 18 | A real OS keychain. | Tests use an in-memory keychain so they never touch the user's. The Secret Service, Keychain and Credential Manager paths of `github.com/zalando/go-keyring` were not exercised here. |

## 8. The Go API in short

```go
svc, err := spotify.New(spotify.Config{Store: spotify.NewKeychainStore()})          // keychain, Spotify's real addresses
defer svc.Close()                                  // stops Soloist and its process group

status := svc.Configure(ctx, core.SpotifyConfig{ClientID: id, SoloistPath: path, DeviceName: name})
svc.SetOptions(spotify.Options{AudioDevice: dev, Exclusive: true, Normalization: spotify.NormalizationFor(false)})

err = svc.Login(ctx, openURL)                      // blocks until the user is back from the browser
err = svc.Logout(ctx)

changes, cancel := svc.StatusChanges()             // latest core.SpotifyStatus on every change
page, err := svc.API().SavedTracks(ctx, 0, 50)
err = svc.Player().Play(ctx, "spotify:album:...", "spotify:track:...")
for ev := range svc.Player().Events() { ... }      // then svc.Player().State() and .Queue()
```

Errors to branch on with `errors.Is`: `ErrNotConfigured`, `ErrNotLoggedIn`, `ErrReauthRequired`, `ErrInvalidClient`, `ErrNotAllowlisted`, `ErrPremiumRequired`, `ErrPlaybackRefused`, `ErrNoActiveDevice`, `ErrSoloistNotFound`, `ErrSoloistInvalid`, `ErrSoloistExpired`, `ErrSoloistNotRunning`, `ErrDeviceNotLoggedIn`, `ErrCommandTimeout`, `ErrInvalidURI`, `ErrUnsupported`, `ErrLoginCancelled`, `ErrLoginDenied`, `ErrStateMismatch`; with `errors.As`: `*RateLimitError`, `*APIError`, `*CommandError`, `*ExitError`.

App mode (3.6) was tested against a fake Web API and a fake MPRIS service on a private bus only. These points rest on how the Spotify app behaves today, which Spotify does not document:

| What the code assumes | If it is wrong |
|---|---|
| The Linux app sends `mpris:trackid` as `/com/spotify/track/<id>` or `spotify:track:<id>`, or at least `xesam:url`. | Nothing is shown as playing. |
| It reports `Volume`, `Shuffle` and `LoopStatus` changes and accepts setting them, and sends `Seeked`. | Those controls do nothing or show an old value until the next track. |
| `OpenUri` with an album, playlist or artist starts playing it, also offline when it is downloaded. | The page opens but nothing plays. |
| The app names its Connect device after the computer. | The lone computer in the list is taken; with two computers Flow says it cannot find this one. |
| MPRIS describes this computer. When the app controls another device (a speaker, a phone) it may show that device's music, and Flow would then pause it when local music starts. | |
| `--minimized` keeps the Windows app in the background; without an activation token the Linux desktop does not focus the window. | A Spotify window appears when Flow starts it. |
