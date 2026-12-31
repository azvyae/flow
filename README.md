# Flow

Flow is a desktop music player for local files and Spotify. It tries to pass audio from the source to the output device unchanged, and it shows what happens to the audio on the way. It runs on Linux, macOS and Windows and is open source (MIT).

Website, downloads and a Spotify setup guide: <https://flow.azvya.dev>

## What it plays

- **Local files:** FLAC, ALAC, WAV and AIFF (lossless), MP3 and Ogg Vorbis (lossy), with gapless playback, a library of albums, artists and songs, and local playlists.
- **Spotify:** your library, playlists and search. Playback goes through Spotify Soloist, Spotify's own headless player, which you install yourself. See [Connecting Spotify](#connecting-spotify). Spotify currently limits Soloist to 160 kbps ([issue 3](https://github.com/spotify/soloist/issues/3)).
- **Sound:** a six-band equalizer with presets (local files, and Spotify on Linux) and a crossfade of up to 12 seconds (local files).

A queue holds either local tracks or Spotify tracks, never both.

## What "lossless" means on each system

The **signal path** view in Flow shows the format of the source, what is sent to the device, and whether the two are identical. When they are not, it says why (resampling, volume, a shared device, Bluetooth, a lossy source).

| System | Wired and USB output | Bluetooth |
|---|---|---|
| Linux | PipeWire. The device is switched to the file's sample rate; exclusive access is optional. | Flow shows the codec in use and lets you choose **LDAC** and its quality, through PipeWire. |
| Windows | WASAPI. The device is switched to the file's sample rate; exclusive access is optional. | Windows has no built-in LDAC, and Flow cannot change the codec. |
| macOS | Core Audio. The device is switched to the file's sample rate; exclusive access is optional. | macOS has no LDAC, and Flow cannot change the codec. |

LDAC compresses audio with loss. For bit-perfect playback, use a compatible wired output and check the signal path.

## Install

Download the file for your system from the [latest release](https://github.com/azvyae/flow/releases/latest).

### Linux

Flow supports Wayland and X11. It uses the system graphics libraries and PipeWire. The packages target Ubuntu 24.04 or later, Debian 13 or later, and Fedora 40 or later.

| File | For | Install |
|---|---|---|
| `Flow-linux-amd64.deb` | Ubuntu, Debian | `sudo apt install ./Flow-linux-amd64.deb` |
| `Flow-linux-x86_64.rpm` | Fedora | `sudo dnf install ./Flow-linux-x86_64.rpm` |
| `Flow-linux-x86_64.AppImage` | other distributions | `chmod +x Flow-linux-x86_64.AppImage`, then run it |

The AppImage uses the same system libraries as the deb and rpm. Run it from a terminal if it reports a missing library. If FUSE is unavailable, run it with `--appimage-extract-and-run`.

### macOS

`Flow-macos.dmg` runs on macOS 13 or later, on Apple Silicon and Intel. Open it and drag Flow to Applications.

Flow is not signed with an Apple Developer ID, so macOS refuses to open it the first time. Try to open it once, then go to **System Settings > Privacy & Security** and choose **Open Anyway** next to the message about Flow. Or remove the download mark in Terminal:

```sh
xattr -dr com.apple.quarantine /Applications/Flow.app
```

### Windows

`Flow-windows-setup.exe` runs on Windows 10 and 11 (64-bit). It installs for your user account without administrator rights.

The installer is not code signed, so SmartScreen may show "Windows protected your PC". Choose **More info**, then **Run anyway**.

## Closing the window

By default, closing the window sends Flow to the tray and music keeps playing. Use **Show Flow** to reopen the window or **Quit Flow** to exit. To quit when you close the window, turn off **Keep playing in the tray when the window closes** in **Settings > General**. Flow also quits on close when the system has no tray.

GNOME needs the AppIndicator extension to show the tray icon. Ubuntu ships it with its GNOME desktop.

## Connecting Spotify

Spotify playback needs the following items. See [Privacy in Flow](PRIVACY.md) before connecting.

1. A **Spotify Premium** account.
2. Your own **Spotify app**, which you register in Spotify's developer dashboard. Flow asks for its client ID.
3. Your own copy of **Spotify Soloist**, downloaded from Spotify. Flow starts it for you but does not include it.
4. A **Soloist API key** from the [developer dashboard](https://developer.spotify.com/dashboard/soloist). Enter it in Flow or use Soloist’s setup command.

Soloist builds stop working 90 days after Spotify publishes them. Flow tells you before that happens; download a newer build then.

Step by step: [docs/spotify.md](docs/spotify.md).

### Spotify policy

- Flow never mixes Spotify audio with other audio: no crossfade or overlap between Spotify and local tracks, and no queue that holds both.
- Flow is free. It has no ads and nothing to buy.
- Flow is not affiliated with or endorsed by Spotify.

## Build from source

You need [Go](https://go.dev/dl/) 1.27 and [Go Task](https://taskfile.dev/). Install the same Task version used in CI and put your Go bin directory on `PATH`.

```sh
go install github.com/go-task/task/v3/cmd/task@v3.55.0
```

On Ubuntu 24.04, install the C compiler and development headers for [Gio](https://gioui.org/doc/install/linux) and PipeWire.

```sh
sudo apt install gcc pkg-config libwayland-dev libx11-dev libx11-xcb-dev \
  libxkbcommon-dev libxkbcommon-x11-dev libegl-dev libgles2-mesa-dev \
  libvulkan-dev libxcursor-dev libxfixes-dev libpipewire-0.3-dev
```

Linux packaging also requires `squashfs-tools`, `binutils`, and `curl`. On macOS, install the Xcode command line tools. On Windows, use a shell with Bash (such as Git Bash). The Windows build uses pure Go, and the installer requires [NSIS 3](https://nsis.sourceforge.io/) on `PATH`.

| Command | Result |
|---|---|
| `task build` | the app for the current system, under `.task/build/` |
| `task run` | builds and opens Flow |
| `task package` | the current system's release files in `bin/` |
| `go test ./...` | runs the tests |
| `task icons` | renders `build/appicon.svg` to a 1024 px PNG and regenerates the Linux, macOS and Windows icons (requires FFmpeg with librsvg) |
| `task notices` | updates `THIRD_PARTY_NOTICES.txt` from `go.mod` |

The version is in `build/config.yml`. A matching tag `v<version>` on GitHub builds and publishes a release.

How Flow is put together, and what it deliberately leaves out, is in [docs/SPEC.md](docs/SPEC.md).

## Licence

[MIT](LICENSE). Copyright © 2026 Azvya Erstevan. Dependencies are listed in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
