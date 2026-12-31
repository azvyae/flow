# Swara

Swara is a desktop music player for local files and Spotify. It tries to pass audio from the source to the output device unchanged, and it shows what happens to the audio on the way. It runs on Linux, macOS and Windows and is open source (MIT).

## What it plays

- **Local files:** FLAC, ALAC, WAV and AIFF (lossless), MP3 and Ogg Vorbis (lossy), with gapless playback, a library of albums, artists and songs, and local playlists.
- **Spotify:** your library, playlists and search, including Spotify Lossless. Playback goes through Spotify Soloist, Spotify's own headless player, which you install yourself. See [Connecting Spotify](#connecting-spotify).

A queue holds either local tracks or Spotify tracks, never both.

## What "lossless" means on each system

The **signal path** view in Swara shows the format of the source, what is sent to the device, and whether the two are identical. When they are not, it says why (resampling, volume, a shared device, Bluetooth, a lossy source).

| System | Wired and USB output | Bluetooth |
|---|---|---|
| Linux | PipeWire. The device is switched to the file's sample rate; exclusive access is optional. | Swara shows the codec in use and lets you choose **LDAC** and its quality, through PipeWire. |
| Windows | WASAPI. The device is switched to the file's sample rate; exclusive access is optional. | Windows has no built-in LDAC, and Swara cannot change the codec. |
| macOS | Core Audio. The device is switched to the file's sample rate; exclusive access is optional. | macOS has no LDAC, and Swara cannot change the codec. |

LDAC compresses audio with loss. For bit-perfect playback, use a compatible wired output and check the signal path.

## Install

Download the file for your system from the [latest release](https://github.com/azvyae/swara/releases/latest).

### Linux

Swara uses the GTK 4, WebKitGTK 6.0 and PipeWire that your distribution provides: Ubuntu 24.04 or later, Debian 13 or later, Fedora 40 or later.

| File | For | Install |
|---|---|---|
| `Swara-linux-amd64.deb` | Ubuntu, Debian | `sudo apt install ./Swara-linux-amd64.deb` |
| `Swara-linux-x86_64.rpm` | Fedora | `sudo dnf install ./Swara-linux-x86_64.rpm` |
| `Swara-linux-x86_64.AppImage` | other distributions | `chmod +x Swara-linux-x86_64.AppImage`, then run it |

The AppImage contains Swara only. It does not bundle WebKitGTK, GTK or PipeWire, so those must be installed; if one is missing, Swara says which. On Ubuntu 24.04 use the `.deb`: it installs the AppArmor profile that WebKitGTK's sandbox needs there, which an AppImage cannot do.

### macOS

`Swara-macos.dmg` runs on macOS 13 or later, on Apple Silicon and Intel. Open it and drag Swara to Applications.

Swara is not signed with an Apple Developer ID, so macOS refuses to open it the first time. Try to open it once, then go to **System Settings > Privacy & Security** and choose **Open Anyway** next to the message about Swara. Or remove the download mark in Terminal:

```sh
xattr -dr com.apple.quarantine /Applications/Swara.app
```

### Windows

`Swara-windows-setup.exe` runs on Windows 10 and 11 (64-bit). It installs for your user account without administrator rights, and installs Microsoft's WebView2 runtime if it is missing.

The installer is not code signed, so SmartScreen may show "Windows protected your PC". Choose **More info**, then **Run anyway**.

## Connecting Spotify

Spotify playback needs the following items. See [Privacy in Swara](PRIVACY.md) before connecting.

1. A **Spotify Premium** account.
2. Your own **Spotify app**, which you register in Spotify's developer dashboard. Swara asks for its client ID.
3. Your own copy of **Spotify Soloist**, downloaded from Spotify. Swara starts it for you but does not include it.
4. A **Soloist API key** from the [developer dashboard](https://developer.spotify.com/dashboard/soloist). Enter it in Swara or use Soloist’s setup command.

Soloist builds stop working 90 days after Spotify publishes them. Swara tells you before that happens; download a newer build then.

Step by step: [docs/spotify.md](docs/spotify.md).

### Spotify policy

- Swara never mixes Spotify audio with other audio: no crossfade or overlap between Spotify and local tracks, and no queue that holds both.
- Swara is free. It has no ads and nothing to buy.
- Swara is not affiliated with or endorsed by Spotify.

## Build from source

You need [Go](https://go.dev/dl/) 1.27, [bun](https://bun.sh) and the Wails 3 command line tool, in the version this project uses:

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
```

On Linux you also need a C compiler and the development packages. On Ubuntu and Debian:

```sh
sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev libpipewire-0.3-dev libasound2-dev
```

On macOS you need the Xcode command line tools. Windows needs nothing more to build; making the installer needs [NSIS](https://nsis.sourceforge.io).

| Command | Result |
|---|---|
| `wails3 dev` | runs Swara and reloads it when the code changes |
| `wails3 build` | the program, in `bin/` |
| `wails3 task package` | the release files for the system you are on, in `bin/` (on Linux also needs `squashfs-tools`) |
| `go test ./...` | runs the tests |

The version is written once, in `build/config.yml`. A tag `v<version>` on GitHub builds and publishes a release.

The app icon is `build/appicon.png` (1024 x 1024). After replacing it, this regenerates the Windows, macOS and Linux icons from it:

```sh
wails3 task icons
```

How Swara is put together, and what it deliberately leaves out, is in [docs/SPEC.md](docs/SPEC.md).

## Licence

[MIT](LICENSE). Copyright © 2026 Azvya Erstevan.
