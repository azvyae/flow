# Flow 0.3.0: contract

Why: Spotify's servers currently limit Soloist to Vorbis 160 kbps (github.com/spotify/soloist/issues/3; reproduced on the user's Premium account with Soloist 2.1.1.26, the settings-file workaround is ignored). The user wants the sound of Spotify's own players, a lossless choice, downloads, and Flow as the default audio player.

## A. The Spotify app as the player

`core.Settings.SpotifyPlayer`: `"app"`, `"soloist"` or `""` (undecided: Soloist when `SoloistPath` is set up, else the app).

- In `app` mode Flow is a remote for the user's own installed Spotify app. Sound quality and downloads are chosen in the Spotify app. Flow never changes its files.
- All systems: Web API player endpoints aimed at the Computer device of this machine. Linux adds MPRIS (`org.mpris.MediaPlayer2.spotify`), which is instant, needs no polling and works offline with downloaded music.
- Flow starts the Spotify app when something should play and it is not running, in the background as far as the system allows, and never quits it.
- `spotifyPlayback` in internal/app/player.go stays the interface. A switch in internal/app implements it and passes calls to Soloist or the app player; changing the setting pauses the old one first. Soloist does not run in `app` mode.
- Local and Spotify audio still never play together, also when the user presses play inside the Spotify app itself.
- `core.SpotifyStatus`: `Player`, `AppFound`, `AppRunning`, `NeedsConsent`.
- Signal path in `app` mode: codec "spotify", tier "" (unknown), reason "unknown". Never claim lossless: Flow cannot see it.

## B. Default audio player

- `flow [files…]`, a file manager's "Open with", and Finder/Explorer open audio files. A running Flow gets them from the second launch. They play at once as a queue, without being added to the library.
- API: `func (p *PlayerService) PlayFiles(paths []string) error`. Track IDs are `local:file:<n>` for this session; everything that takes local track IDs in the queue accepts them, artwork included. They are not restored on start.
- Registration: Linux desktop entry `MimeType=` and `Exec=flow %F`; Windows ProgIDs, Capabilities and RegisteredApplications in the installer; macOS CFBundleDocumentTypes plus the open-files Apple event. Flow never makes itself the default without being asked: Settings has a button (`desktop.MakeDefaultPlayer() error`, `desktop.IsDefaultPlayer() (bool, error)`).

## C. Interface (orchestrator, internal/ui)
