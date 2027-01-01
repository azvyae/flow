// Every sentence of the site. `code`, **a label in the app**, [words](a name in LINKS or PATHS).
import type { Lang, PageKey } from "./site";

type Entry = { title: string; body: string[] };
/** Words for one of the names `signal()` gives. */
type Signal = Record<string, string>;

export interface Copy {
    pages: Record<PageKey | "lost", { title: string; description: string }>;
    nav: Record<PageKey, string>;
    skip: string;
    menu: string;
    language: string;
    copy: string;
    copied: string;
    hero: {
        h1: string;
        lead: string;
        limit: string;
        get: string;
        getFor: string;
        source: string;
        alt: string;
    };
    signal: {
        title: string;
        lead: string;
        note: string;
        controls: Record<
            "source" | "device" | "settings" | "exclusive" | "volume" | "equalizer" | "before" | "after",
            string
        >;
        options: Signal;
        heads: Record<"path" | "source" | "sent", string>;
        verdict: Record<"perfect" | "changed", string>;
        values: Signal;
        reasons: Signal;
    };
    spotify: { title: string; body: string[]; needTitle: string; needs: string[]; guide: string };
    table: { title: string; local: string; spotify: string; rows: [string, string, string?][] };
    equalizer: { title: string; body: string[]; alt: string };
    library: { title: string; body: string[]; altLibrary: string; altSongs: string };
    quiet: { title: string; items: [string, string][] };
    untested: { title: string; body: string };
    close: { title: string; body: string };
    setup: {
        h1: string;
        lead: string;
        beforeTitle: string;
        before: string[];
        stepsTitle: string;
        steps: (Entry & { address?: true; files?: true })[];
        /** Follows the address in step 1. */
        save: string;
        systems: Record<"windows" | "macos" | "linux", string>;
        afterTitle: string;
        after: Entry[];
        troubleTitle: string;
        trouble: Entry[];
    };
    download: {
        h1: string;
        lead: string;
        systems: Record<"linux" | "macos" | "windows", { needs: string }>;
        linux: { deb: string; rpm: string; appimage: string; note: string };
        get: string;
        first: string;
        macos: { steps: string[]; terminal: string };
        windows: { steps: string[] };
        untested: string;
        nextTitle: string;
        next: string;
    };
    privacy: {
        h1: string;
        lead: string;
        parts: Entry[];
        placesTitle: string;
        places: [string, string, string];
    };
    lost: { h1: string; body: string; home: string };
    foot: { line: string; trade: string; by: string; report: string; licence: string };
}

export const COPY: Record<Lang, Copy> = {
    en: {
        pages: {
            home: {
                title: "Flow: Audio Player for Spotify and Local Files",
                description:
                    "A free, open-source audio player for Spotify and local files on Linux, macOS and Windows. It shows what happens to the sound on its way to your device.",
            },
            setup: {
                title: "Set up Spotify in Flow, step by step",
                description:
                    "Connect Spotify to Flow in five steps: create a client ID, sign in, download Soloist, get its key and choose Flow once. No programming needed.",
            },
            download: {
                title: "Download Flow for Linux, macOS and Windows",
                description:
                    "Get Flow as a deb, rpm or AppImage for Linux, a dmg for macOS or an installer for Windows, and see how to open it for the first time on each system.",
            },
            privacy: {
                title: "Privacy in Flow: what it stores and where",
                description:
                    "Flow has no account, no analytics and no ads. This page lists what it saves on your computer, in which folder, and what goes to Spotify if you connect it.",
            },
            lost: { title: "Page not found", description: "This page does not exist." },
        },
        nav: { home: "Flow", setup: "Spotify setup", download: "Download", privacy: "Privacy" },
        skip: "Skip to the content",
        menu: "Pages",
        language: "Language",
        copy: "Copy",
        copied: "Copied",
        hero: {
            h1: "Plays your music files as they are. Plays Spotify too.",
            lead: "Flow is an audio player for Spotify and local files. It is free, open source, and runs on Linux, macOS and Windows.",
            limit: "Spotify plays at up to 160 kbps for now. [Here is why](home#spotify).",
            get: "Download Flow",
            getFor: "Download for",
            source: "Source code",
            alt: "Flow’s window with a grid of albums. A panel called Signal Path is open and says Bit-perfect: a 24-bit, 96 kHz FLAC file goes to a USB DAC without a change.",
        },
        signal: {
            title: "See what happens to the sound on its way out",
            lead: "While music plays, Flow tells you what the file is, what your device gets, and whether the two are the same. If they are not, it says why. Change something and see.",
            note: "The devices here are examples. In the app, this panel shows your own.",
            controls: {
                source: "Playing",
                device: "Playing on",
                settings: "Settings in Flow",
                exclusive: "Exclusive Mode",
                volume: "Volume",
                equalizer: "Equalizer",
                before: "Source",
                after: "Your device",
            },
            options: {
                flac: "FLAC file",
                mp3: "MP3 file",
                spotify: "Spotify",
                dac: "USB DAC",
                speakers: "Laptop speakers",
                bluetooth: "Bluetooth, LDAC",
            },
            heads: { path: "Signal Path", source: "Source", sent: "Sent to device" },
            verdict: { perfect: "Bit-perfect", changed: "Not bit-perfect" },
            values: {
                "verdict-0": "The samples reach the device exactly as they are in the source.",
                "verdict-1": "The audio is changed in one place on the way.",
                "verdict-2": "The audio can change along the way for these reasons.",
                "source-flac": "FLAC · 24-bit/96 kHz · Stereo",
                "source-mp3": "MP3 · 44.1 kHz · Stereo · 320 kbps",
                "source-spotify": "Spotify through Soloist · 160 kbps",
                "out-96-24": "24-bit/96 kHz",
                "out-48-24": "24-bit/48 kHz",
                "out-48": "48 kHz",
                "out-44.1": "44.1 kHz",
                "mode-exclusive": "Exclusive",
                "mode-shared": "Shared",
                "device-dac": "USB · up to 24-bit/192 kHz",
                "device-speakers": "Built-in · up to 24-bit/48 kHz",
                "device-bluetooth": "Bluetooth · LDAC, on Linux only",
            },
            reasons: {
                lossy: "The source uses MP3, a lossy format that removes some audio detail.",
                limit: "Spotify currently limits Soloist to 160 kbps.",
                "resampled-flac": "Converted from 96 kHz to 48 kHz, a rate this device accepts.",
                resampled: "Converted from 44.1 kHz to 48 kHz, a rate this device accepts.",
                volume: "The volume in Flow is below 100%, so the samples are scaled.",
                equalizer: "The equalizer is on, so the samples are changed.",
                "equalizer-spotify":
                    "The equalizer is on, so the samples are changed. For Spotify it works on Linux only.",
                shared: "The device is shared with other apps, so the system mixer may change the audio.",
                bluetooth: "Bluetooth compresses the audio again with LDAC.",
            },
        },
        spotify: {
            title: "Spotify plays at up to 160 kbps for now",
            body: [
                "Flow plays Spotify through Soloist, a small player without a window that Spotify makes itself. At the moment Spotify’s servers send Soloist 160 kbps at most, whatever your plan or quality setting. The [public report](limit) is on Soloist’s own page.",
                "Flow cannot change this. If you want Spotify’s higher qualities or its downloads, use Spotify’s own app.",
            ],
            needTitle: "What you need",
            needs: [
                "Spotify Premium",
                "Your own client ID, free from Spotify’s developer site",
                "Your own copy of Soloist, and a key for it",
            ],
            guide: "Set up Spotify",
        },
        table: {
            title: "What works with what",
            local: "Local files",
            spotify: "Spotify",
            rows: [
                ["Sound", "Lossless, if the file is", "Up to 160 kbps for now"],
                [
                    "What it plays",
                    "FLAC, ALAC, WAV, AIFF, MP3 and Ogg Vorbis, without gaps",
                    "Your library, your playlists and search",
                ],
                ["Equalizer", "Linux, macOS and Windows", "Linux only"],
                ["Crossfade", "Up to 12 seconds", "No. Spotify does not let other apps mix its tracks"],
                ["Without internet", "Yes", "No"],
                [
                    "Choosing LDAC for Bluetooth",
                    "Linux only, through the system. LDAC is good, but it is not lossless",
                ],
                ["What it needs", "A folder with music", "Premium, your own client ID, Soloist and its key"],
            ],
        },
        equalizer: {
            title: "An equalizer, and a crossfade",
            body: [
                "Six bands, a few presets, and changes you hear while the music plays. Crossfade blends the end of one local song into the start of the next, and leaves the songs of one album alone.",
                "Both are optional. When they are off, they do not touch the samples.",
            ],
            alt: "The equalizer in Flow, with six sliders and a list of presets.",
        },
        library: {
            title: "Your folders become a library",
            body: [
                "Choose the folders your music is in. Flow reads the tags and covers and sorts everything into albums, artists and songs. Your files stay where they are.",
                "You can make playlists, search, and open a single file from the file manager.",
            ],
            altLibrary: "Albums in Flow: a grid of covers, with playlists in the sidebar.",
            altSongs: "One album in Flow, with its cover, its year and ten songs. The third one is playing.",
        },
        quiet: {
            title: "Then it stays out of the way",
            items: [
                [
                    "It keeps playing in the tray",
                    "Close the window and the music goes on. Prefer it to quit? That is one switch in Settings.",
                ],
                [
                    "Your media keys work",
                    "Play, pause and skip from the keyboard, or from your system’s own media controls.",
                ],
                [
                    "It uses little memory",
                    "About 100 MB with the window open and about 67 MB in the tray, measured on one Linux laptop. Soloist, for Spotify, needs about 35 MB more.",
                ],
            ],
        },
        untested: {
            title: "What we have not tried",
            body: "We have not yet listened to Flow on Windows or macOS, or through a real LDAC headset. The code for them is there and runs through automatic tests. If you try one of these, [tell us how it went](issues).",
        },
        close: {
            title: "Free, and open to read",
            body: "Flow has no ads, no account and nothing to buy. The code is on [GitHub](source) under the [MIT licence](licence).",
        },
        setup: {
            h1: "Set up Spotify in Flow",
            lead: "Spotify asks everyone who uses another player to bring their own keys. It is a one-time job of five steps, mostly copy and paste. You do not have to write any code.",
            beforeTitle: "Before you start",
            before: [
                "You need **Spotify Premium**. Free accounts cannot play in Flow.",
                "Spotify plays at up to **160 kbps** in Flow for now. Spotify [sets this limit](limit), and no setting changes it.",
                "Soloist, the part that plays, runs on 64-bit Windows and Linux, and on Macs with Apple Silicon. On an Intel Mac, Flow plays local files only.",
                "Install Flow first. It is on the [download page](download).",
            ],
            stepsTitle: "The five steps",
            steps: [
                {
                    title: "Create a client ID",
                    body: [
                        "In Flow, open **Spotify Setup** in the sidebar and press **Copy Address and Open Spotify**. Your browser opens [Spotify’s form for a new app](create). Sign in with your Spotify account if it asks.",
                        "Give the app a name, such as “My player”, and a short description. The name may not contain the word Spotify.",
                        "Under **Redirect URIs**, paste the address Flow copied. It has to be exactly this:",
                    ],
                    address: true,
                },
                {
                    title: "Sign in",
                    body: [
                        "On the page of your new app, copy the **Client ID**. It has 32 letters and digits. Leave the client secret where it is: Flow does not use it.",
                        "Paste the ID into Flow. The sign-in page opens by itself. Agree there, then go back to Flow.",
                    ],
                },
                {
                    title: "Download Soloist",
                    body: [
                        "Press **Download Soloist** in Flow, or open [Spotify’s download page](soloist). Take the file for your system:",
                        "Save it in your Downloads folder and leave it as it is. Flow finds it there and unpacks it. If you saved it somewhere else, unpack it yourself, press **Choose File…** in Flow and pick the file.",
                    ],
                    files: true,
                },
                {
                    title: "Get the key for Soloist",
                    body: [
                        "Press **Get the Key**. [Spotify’s page for the key](key) opens. Create a key there and copy it.",
                        "Paste it into Flow and press **Continue**. Flow hands it to Soloist and does not keep it. Treat the key like a password.",
                    ],
                },
                {
                    title: "Choose Flow once",
                    body: [
                        "Open Spotify on your phone or computer, on the same network, and play a song. Tap the devices button and choose **Flow**.",
                        "Flow notices this by itself and says **Spotify is ready**. You do this once. After that Flow plays on any network.",
                    ],
                },
            ],
            save: "Accept Spotify’s terms at the bottom of the form and save.",
            systems: { windows: "Windows", macos: "Mac with Apple Silicon", linux: "Linux" },
            afterTitle: "What comes back later",
            after: [
                {
                    title: "Every 90 days: a new Soloist",
                    body: [
                        "Spotify lets each version of Soloist work for 90 days after it was made. Flow shows the date. Download the new one, as in [step 3](setup#step-3).",
                    ],
                },
                {
                    title: "Every 180 days: sign in again",
                    body: ["Spotify’s sign-ins last six months. Flow asks you when it is time."],
                },
            ],
            troubleTitle: "If something does not work",
            trouble: [
                {
                    title: "Spotify says the redirect address is wrong",
                    body: [
                        "Open your app on [Spotify’s dashboard](dashboard), look at its Redirect URIs, and compare them with the address in [step 1](setup#step-1). It starts with `http`, not `https`, and `localhost` is not accepted.",
                    ],
                },
                {
                    title: "Flow does not find Soloist",
                    body: [
                        "Check that the file is in your Downloads folder and that its name still starts with `soloist`. Or unpack it, press **Choose File…** and pick it yourself.",
                    ],
                },
                {
                    title: "Soloist does not accept the key",
                    body: [
                        "Copy the whole key again and paste it once more. The account that made the key needs Premium.",
                    ],
                },
                {
                    title: "Flow is not in the list of devices",
                    body: [
                        "Keep Flow open, and check that both devices are on the same network. A guest network often keeps devices apart.",
                    ],
                },
                {
                    title: "Spotify says Flow is unavailable",
                    body: [
                        "Look at the other devices in the list. If they are unavailable too, Spotify itself is stuck. Play a song in [Spotify’s web player](webplayer), close Spotify on your phone, open it again and choose **Flow**. It can take a few minutes.",
                    ],
                },
                {
                    title: "Someone else wants to use your client ID",
                    body: [
                        "Add them under **User Management** of your app on [Spotify’s dashboard](dashboard), five people at most. They can also create their own.",
                    ],
                },
                {
                    title: "You want to disconnect",
                    body: [
                        "Sign out in Flow, then remove your app’s access on [your Spotify account page](access). Soloist keeps its own data, and [the privacy page](privacy#soloist) says where.",
                    ],
                },
            ],
        },
        download: {
            h1: "Download Flow",
            lead: "These links always lead to the [newest version](release).",
            systems: {
                linux: { needs: "Ubuntu 24.04, Debian 13, Fedora 40 or later, 64-bit" },
                macos: { needs: "macOS 13 or later, Apple Silicon and Intel" },
                windows: { needs: "Windows 10 and 11, 64-bit" },
            },
            linux: {
                deb: "Ubuntu and Debian",
                rpm: "Fedora",
                appimage: "Other distributions",
                note: "On GNOME, the tray icon needs the AppIndicator extension. Ubuntu already has it.",
            },
            get: "Download",
            first: "Opening it for the first time",
            macos: {
                steps: [
                    "Open the file and drag Flow to Applications.",
                    "Open Flow once. macOS refuses, because Flow is not signed with an Apple Developer ID.",
                    "Go to **System Settings > Privacy & Security** and choose **Open Anyway** next to the message about Flow.",
                ],
                terminal: "Or do the last step in Terminal:",
            },
            windows: {
                steps: [
                    "Run the file. It installs for your account and does not ask for an administrator.",
                    "The installer is not signed, so Windows may say “Windows protected your PC”. Choose **More info**, then **Run anyway**.",
                ],
            },
            untested:
                "We have not listened to Flow on macOS or Windows ourselves yet. If the sound is off, [please report it](issues).",
            nextTitle: "Then",
            next: "For your own files, choose a music folder and you are done. For Spotify, follow [the setup guide](setup).",
        },
        privacy: {
            h1: "What Flow stores, and where",
            lead: "Flow has no account, no analytics and no ads, and we have no server that it talks to. You can use it without connecting Spotify.",
            placesTitle: "The folders",
            places: ["System", "Library, playlists, settings", "Covers"],
            parts: [
                {
                    title: "On your computer",
                    body: [
                        "Flow makes a list of the music in the folders you choose. It saves their paths and tags, your playlists, your settings and the size of the window. It also keeps small copies of covers. Your music is not uploaded.",
                        "If continuing where you left off is turned on, Flow saves the local queue and the position. Turning it off clears them the next time you quit normally.",
                        "The song that is playing can show up in the tray menu and in your system’s media controls, also on the lock screen.",
                    ],
                },
                {
                    title: "If you connect Spotify",
                    body: [
                        "Flow then talks to Spotify directly. Spotify receives your sign-in, what you search for, requests for your library and covers, and commands such as play and pause. [Spotify’s privacy policy](spotifyPrivacy) applies to that.",
                        "Your sign-in is saved in your system’s keychain. Your client ID, the place of Soloist and the device name are in the settings. What Flow loads from your Spotify library stays in memory and is gone when you quit.",
                    ],
                },
                {
                    title: "What Soloist keeps",
                    body: [
                        "Soloist is Spotify’s program and has its own folder with its key, a device identity and its session. On Linux that is `~/.local/share/soloist`, on macOS `~/Library/Application Support/soloist`, on Windows `%LOCALAPPDATA%\\soloist\\data`.",
                    ],
                },
                {
                    title: "Deleting everything",
                    body: [
                        "Sign out of Spotify in Flow to delete the saved sign-in. Remove the access on [your Spotify account page](access) as well. Delete Soloist’s folder if you want its session gone.",
                        "Then quit Flow and delete its two folders above. Your playlists and settings go with them. Your music files stay.",
                    ],
                },
                {
                    title: "This website",
                    body: [
                        "The site sets no cookies and has no analytics. Cloudflare hosts it, and the downloads come from GitHub. Both receive your IP address, as any website does.",
                    ],
                },
            ],
        },
        lost: {
            h1: "There is nothing on this page",
            body: "The address may be old or have a typo in it.",
            home: "Go to the front page",
        },
        foot: {
            line: "Audio player for Spotify and local files.",
            trade: "Flow is not made, endorsed or sponsored by Spotify. Spotify is a trademark of Spotify AB.",
            by: "Made by Azvya",
            report: "Report a problem",
            licence: "MIT licence",
        },
    },
    id: {
        pages: {
            home: {
                title: "Flow: Pemutar Audio untuk Spotify dan File Lokal",
                description:
                    "Pemutar audio gratis dan open source untuk Spotify dan file lokal di Linux, macOS, dan Windows. Kelihatan apa yang terjadi pada suara sampai ke perangkatmu.",
            },
            setup: {
                title: "Cara pasang Spotify di Flow, langkah demi langkah",
                description:
                    "Sambungkan Spotify ke Flow dalam lima langkah: buat client ID, masuk, unduh Soloist, ambil kuncinya, lalu pilih Flow sekali. Tidak perlu bisa ngoding.",
            },
            download: {
                title: "Unduh Flow untuk Linux, macOS, dan Windows",
                description:
                    "Unduh Flow dalam bentuk deb, rpm, atau AppImage untuk Linux, dmg untuk macOS, atau installer untuk Windows, plus cara membukanya pertama kali.",
            },
            privacy: {
                title: "Privasi di Flow: apa yang disimpan dan di mana",
                description:
                    "Flow tidak punya akun, analitik, atau iklan. Di sini ada daftar yang disimpan di komputermu, foldernya, dan apa yang dikirim ke Spotify kalau disambungkan.",
            },
            lost: { title: "Halaman tidak ditemukan", description: "Halaman ini tidak ada." },
        },
        nav: { home: "Flow", setup: "Pasang Spotify", download: "Unduh", privacy: "Privasi" },
        skip: "Langsung ke isi",
        menu: "Halaman",
        language: "Bahasa",
        copy: "Salin",
        copied: "Tersalin",
        hero: {
            h1: "Putar file musikmu apa adanya. Spotify juga bisa.",
            lead: "Flow adalah pemutar audio untuk Spotify dan file lokal. Gratis, open source, dan jalan di Linux, macOS, dan Windows.",
            limit: "Untuk sekarang Spotify diputar maksimal 160 kbps. [Ini alasannya](home#spotify).",
            get: "Unduh Flow",
            getFor: "Unduh untuk",
            source: "Kode sumber",
            alt: "Jendela Flow dengan deretan album. Panel Signal Path terbuka dan menunjukkan Bit-perfect: file FLAC 24-bit, 96 kHz sampai ke USB DAC tanpa berubah.",
        },
        signal: {
            title: "Lihat apa yang terjadi pada suara di jalan",
            lead: "Selama musik diputar, Flow menunjukkan filenya seperti apa, apa yang diterima perangkatmu, dan apakah keduanya sama. Kalau tidak sama, ada alasannya. Coba ubah sesuatu.",
            note: "Perangkat di sini cuma contoh. Di aplikasinya, panel ini menampilkan perangkatmu sendiri, dalam bahasa Inggris.",
            controls: {
                source: "Yang diputar",
                device: "Diputar di",
                settings: "Pengaturan di Flow",
                exclusive: "Exclusive Mode",
                volume: "Volume",
                equalizer: "Equalizer",
                before: "Sumber",
                after: "Perangkatmu",
            },
            options: {
                flac: "File FLAC",
                mp3: "File MP3",
                spotify: "Spotify",
                dac: "USB DAC",
                speakers: "Speaker laptop",
                bluetooth: "Bluetooth, LDAC",
            },
            heads: { path: "Jalur sinyal", source: "Sumber", sent: "Dikirim ke perangkat" },
            verdict: { perfect: "Bit-perfect", changed: "Tidak bit-perfect" },
            values: {
                "verdict-0": "Suara sampai di perangkat persis seperti di sumbernya.",
                "verdict-1": "Suara berubah di satu tempat dalam perjalanan.",
                "verdict-2": "Suara bisa berubah di jalan karena hal-hal ini.",
                "source-flac": "FLAC · 24-bit/96 kHz · Stereo",
                "source-mp3": "MP3 · 44.1 kHz · Stereo · 320 kbps",
                "source-spotify": "Spotify lewat Soloist · 160 kbps",
                "out-96-24": "24-bit/96 kHz",
                "out-48-24": "24-bit/48 kHz",
                "out-48": "48 kHz",
                "out-44.1": "44.1 kHz",
                "mode-exclusive": "Eksklusif",
                "mode-shared": "Dipakai bersama",
                "device-dac": "USB · sampai 24-bit/192 kHz",
                "device-speakers": "Bawaan · sampai 24-bit/48 kHz",
                "device-bluetooth": "Bluetooth · LDAC, hanya di Linux",
            },
            reasons: {
                lossy: "Sumbernya MP3, format lossy yang membuang sebagian detail suara.",
                limit: "Saat ini Spotify membatasi Soloist di 160 kbps.",
                "resampled-flac": "Diubah dari 96 kHz ke 48 kHz, sesuai kemampuan perangkat ini.",
                resampled: "Diubah dari 44.1 kHz ke 48 kHz, sesuai kemampuan perangkat ini.",
                volume: "Volume di Flow di bawah 100%, jadi suaranya diperkecil lewat perhitungan.",
                equalizer: "Equalizer menyala, jadi suaranya diubah.",
                "equalizer-spotify":
                    "Equalizer menyala, jadi suaranya diubah. Untuk Spotify ini hanya jalan di Linux.",
                shared: "Perangkat dipakai bersama aplikasi lain, jadi mixer sistem bisa mengubah suaranya.",
                bluetooth: "Bluetooth mengompres suaranya lagi dengan LDAC.",
            },
        },
        spotify: {
            title: "Untuk sekarang, Spotify maksimal 160 kbps",
            body: [
                "Flow memutar Spotify lewat Soloist, pemutar kecil tanpa jendela yang dibuat Spotify sendiri. Saat ini server Spotify mengirim paling tinggi 160 kbps ke Soloist, apa pun paket dan pengaturan kualitasmu. [Laporan publiknya](limit) ada di halaman Soloist.",
                "Flow tidak bisa mengubah ini. Kalau kamu mau kualitas Spotify yang lebih tinggi atau fitur unduhannya, pakai aplikasi Spotify.",
            ],
            needTitle: "Yang kamu perlukan",
            needs: [
                "Spotify Premium",
                "Client ID milikmu sendiri, gratis dari situs developer Spotify",
                "Soloist yang kamu unduh sendiri, beserta kuncinya",
            ],
            guide: "Pasang Spotify",
        },
        table: {
            title: "Apa yang jalan di mana",
            local: "File lokal",
            spotify: "Spotify",
            rows: [
                ["Suara", "Lossless, kalau filenya memang lossless", "Maksimal 160 kbps untuk sekarang"],
                [
                    "Yang bisa diputar",
                    "FLAC, ALAC, WAV, AIFF, MP3, dan Ogg Vorbis, tanpa jeda antarlagu",
                    "Koleksimu, playlist, dan pencarian",
                ],
                ["Equalizer", "Linux, macOS, dan Windows", "Hanya di Linux"],
                [
                    "Crossfade",
                    "Sampai 12 detik",
                    "Tidak ada. Spotify tidak mengizinkan aplikasi lain mencampur lagunya",
                ],
                ["Tanpa internet", "Bisa", "Tidak bisa"],
                [
                    "Memilih LDAC untuk Bluetooth",
                    "Hanya di Linux, lewat sistemnya. LDAC bagus, tapi tidak lossless",
                ],
                [
                    "Yang dibutuhkan",
                    "Folder berisi musik",
                    "Premium, client ID sendiri, Soloist dan kuncinya",
                ],
            ],
        },
        equalizer: {
            title: "Ada equalizer, ada crossfade",
            body: [
                "Enam band, beberapa preset, dan perubahannya langsung terdengar saat musik diputar. Crossfade menyambung akhir satu lagu lokal ke awal lagu berikutnya, dan tidak mengganggu lagu-lagu dalam satu album.",
                "Keduanya opsional. Kalau dimatikan, suaranya tidak disentuh.",
            ],
            alt: "Equalizer di Flow, dengan enam slider dan daftar preset.",
        },
        library: {
            title: "Folder musikmu jadi koleksi yang rapi",
            body: [
                "Pilih folder tempat musikmu. Flow membaca tag dan sampulnya, lalu menyusunnya per album, artis, dan lagu. Filenya tetap di tempatnya.",
                "Kamu bisa bikin playlist, mencari lagu, dan membuka satu file langsung dari pengelola file.",
            ],
            altLibrary: "Halaman album di Flow: deretan sampul, dengan playlist di bilah samping.",
            altSongs:
                "Satu album di Flow, dengan sampul, tahun, dan sepuluh lagu. Lagu ketiga sedang diputar.",
        },
        quiet: {
            title: "Sesudah itu dia tidak mengganggu",
            items: [
                [
                    "Tetap jalan di tray",
                    "Tutup jendelanya dan musik jalan terus. Mau langsung keluar saja? Ada satu tombolnya di Settings.",
                ],
                [
                    "Tombol media di keyboard berfungsi",
                    "Putar, jeda, dan lewati lagu dari keyboard, atau dari kontrol media bawaan sistemmu.",
                ],
                [
                    "Memorinya kecil",
                    "Sekitar 100 MB saat jendelanya terbuka dan sekitar 67 MB di tray, diukur di satu laptop Linux. Soloist untuk Spotify butuh sekitar 35 MB lagi.",
                ],
            ],
        },
        untested: {
            title: "Yang belum kami coba",
            body: "Kami belum mendengarkan Flow langsung di Windows atau macOS, dan belum pakai headset LDAC sungguhan. Kodenya sudah ada dan lolos tes otomatis. Kalau kamu mencobanya, [ceritakan hasilnya](issues).",
        },
        close: {
            title: "Gratis, dan kodenya terbuka",
            body: "Tidak ada iklan, akun, atau yang perlu dibeli. Kodenya ada di [GitHub](source) dengan [lisensi MIT](licence).",
        },
        setup: {
            h1: "Pasang Spotify di Flow",
            lead: "Spotify meminta setiap orang yang memakai pemutar lain untuk membawa kuncinya sendiri. Cukup sekali, lima langkah, kebanyakan salin dan tempel. Tidak perlu menulis kode.",
            beforeTitle: "Sebelum mulai",
            before: [
                "Kamu perlu **Spotify Premium**. Akun gratis tidak bisa memutar lagu di Flow.",
                "Untuk sekarang Spotify di Flow maksimal **160 kbps**. Batas ini [dari Spotify](limit), dan tidak ada pengaturan yang bisa mengubahnya.",
                "Soloist, bagian yang memutar lagunya, jalan di Windows dan Linux 64-bit, dan di Mac dengan Apple Silicon. Di Mac Intel, Flow hanya bisa memutar file lokal.",
                "Pasang Flow dulu, ada di [halaman unduhan](download).",
            ],
            stepsTitle: "Lima langkahnya",
            steps: [
                {
                    title: "Buat client ID",
                    body: [
                        "Di Flow, buka **Spotify Setup** di bilah samping dan tekan **Copy Address and Open Spotify**. Browser membuka [formulir aplikasi baru di Spotify](create). Masuk dengan akun Spotify-mu kalau diminta.",
                        "Isi nama aplikasinya, misalnya “Pemutar saya”, dan deskripsi singkat. Namanya tidak boleh mengandung kata Spotify.",
                        "Di **Redirect URIs**, tempel alamat yang tadi disalin Flow. Harus persis seperti ini:",
                    ],
                    address: true,
                },
                {
                    title: "Masuk",
                    body: [
                        "Di halaman aplikasi barumu, salin **Client ID**. Isinya 32 huruf dan angka. Client secret biarkan saja, Flow tidak memakainya.",
                        "Tempel ID itu di Flow. Halaman masuk terbuka sendiri. Setujui di sana, lalu kembali ke Flow.",
                    ],
                },
                {
                    title: "Unduh Soloist",
                    body: [
                        "Tekan **Download Soloist** di Flow, atau buka [halaman unduhan Spotify](soloist). Ambil file untuk sistemmu:",
                        "Simpan di folder Downloads dan biarkan apa adanya. Flow menemukannya di sana dan membukanya sendiri. Kalau kamu menyimpannya di tempat lain, ekstrak dulu, lalu tekan **Choose File…** di Flow dan pilih filenya.",
                    ],
                    files: true,
                },
                {
                    title: "Ambil kunci untuk Soloist",
                    body: [
                        "Tekan **Get the Key**. [Halaman kunci di Spotify](key) terbuka. Buat kunci di sana, lalu salin.",
                        "Tempel di Flow dan tekan **Continue**. Flow meneruskannya ke Soloist dan tidak menyimpannya. Jaga kunci ini seperti kata sandi.",
                    ],
                },
                {
                    title: "Pilih Flow sekali",
                    body: [
                        "Buka Spotify di HP atau komputer, di jaringan yang sama, lalu putar lagu. Ketuk tombol perangkat dan pilih **Flow**.",
                        "Flow tahu sendiri dan menampilkan **Spotify is ready**. Cukup sekali. Setelah itu Flow bisa dipakai di jaringan mana pun.",
                    ],
                },
            ],
            save: "Setujui ketentuan Spotify di bagian bawah formulir, lalu simpan.",
            systems: { windows: "Windows", macos: "Mac dengan Apple Silicon", linux: "Linux" },
            afterTitle: "Yang perlu diulang nanti",
            after: [
                {
                    title: "Tiap 90 hari: Soloist baru",
                    body: [
                        "Setiap versi Soloist hanya jalan 90 hari sejak dibuat. Itu aturan Spotify, dan Flow menampilkan tanggalnya. Unduh yang baru seperti di [langkah 3](setup#step-3).",
                    ],
                },
                {
                    title: "Tiap 180 hari: masuk lagi",
                    body: [
                        "Izin masuk dari Spotify berlaku enam bulan. Flow memberi tahu kalau sudah waktunya.",
                    ],
                },
            ],
            troubleTitle: "Kalau ada yang tidak jalan",
            trouble: [
                {
                    title: "Spotify bilang alamat redirect salah",
                    body: [
                        "Buka aplikasimu di [dashboard Spotify](dashboard), lihat bagian Redirect URIs, dan cocokkan dengan alamat di [langkah 1](setup#step-1). Awalannya `http`, bukan `https`, dan `localhost` tidak diterima.",
                    ],
                },
                {
                    title: "Flow tidak menemukan Soloist",
                    body: [
                        "Pastikan filenya ada di folder Downloads dan namanya masih diawali `soloist`. Atau ekstrak, tekan **Choose File…**, lalu pilih sendiri.",
                    ],
                },
                {
                    title: "Soloist menolak kuncinya",
                    body: [
                        "Salin lagi kuncinya sampai lengkap dan tempel ulang. Akun yang membuat kunci harus Premium.",
                    ],
                },
                {
                    title: "Flow tidak muncul di daftar perangkat",
                    body: [
                        "Biarkan Flow terbuka, dan pastikan kedua perangkat ada di jaringan yang sama. Wi-Fi tamu sering memisahkan perangkat satu sama lain.",
                    ],
                },
                {
                    title: "Spotify bilang Flow unavailable",
                    body: [
                        "Lihat perangkat lain di daftar itu. Kalau semuanya unavailable, Spotify-nya yang macet. Putar lagu di [web player Spotify](webplayer), tutup Spotify di HP, buka lagi, lalu pilih **Flow**. Kadang perlu beberapa menit.",
                    ],
                },
                {
                    title: "Ada orang lain yang mau memakai client ID-mu",
                    body: [
                        "Tambahkan dia di **User Management** pada aplikasimu di [dashboard Spotify](dashboard), paling banyak lima orang. Dia juga bisa membuat client ID sendiri.",
                    ],
                },
                {
                    title: "Mau memutus sambungan",
                    body: [
                        "Keluar dari Spotify di Flow, lalu cabut akses aplikasimu di [halaman akun Spotify](access). Soloist menyimpan datanya sendiri, tempatnya ada di [halaman privasi](privacy#soloist).",
                    ],
                },
            ],
        },
        download: {
            h1: "Unduh Flow",
            lead: "Tautan di sini selalu menuju [versi terbaru](release).",
            systems: {
                linux: { needs: "Ubuntu 24.04, Debian 13, Fedora 40 atau lebih baru, 64-bit" },
                macos: { needs: "macOS 13 atau lebih baru, Apple Silicon dan Intel" },
                windows: { needs: "Windows 10 dan 11, 64-bit" },
            },
            linux: {
                deb: "Ubuntu dan Debian",
                rpm: "Fedora",
                appimage: "Distribusi lain",
                note: "Di GNOME, ikon tray butuh ekstensi AppIndicator. Ubuntu sudah punya.",
            },
            get: "Unduh",
            first: "Membuka pertama kali",
            macos: {
                steps: [
                    "Buka filenya dan seret Flow ke Applications.",
                    "Buka Flow sekali. macOS akan menolak, karena Flow belum ditandatangani dengan Apple Developer ID.",
                    "Buka **System Settings > Privacy & Security** dan pilih **Open Anyway** di sebelah pesan tentang Flow.",
                ],
                terminal: "Langkah terakhir juga bisa lewat Terminal:",
            },
            windows: {
                steps: [
                    "Jalankan filenya. Flow dipasang untuk akunmu saja, tanpa minta izin administrator.",
                    "Installernya belum ditandatangani, jadi Windows bisa menampilkan “Windows protected your PC”. Pilih **More info**, lalu **Run anyway**.",
                ],
            },
            untested:
                "Kami sendiri belum mendengarkan Flow di macOS atau Windows. Kalau suaranya aneh, [tolong laporkan](issues).",
            nextTitle: "Lalu",
            next: "Untuk file sendiri, pilih folder musikmu dan selesai. Untuk Spotify, ikuti [panduan pasangnya](setup).",
        },
        privacy: {
            h1: "Apa yang disimpan Flow, dan di mana",
            lead: "Flow tidak punya akun, analitik, atau iklan, dan tidak ada server kami yang dihubunginya. Kamu juga bisa memakainya tanpa Spotify.",
            placesTitle: "Foldernya",
            places: ["Sistem", "Koleksi, playlist, pengaturan", "Sampul"],
            parts: [
                {
                    title: "Di komputermu",
                    body: [
                        "Flow membuat daftar musik dari folder yang kamu pilih. Yang disimpan: lokasi file dan tagnya, playlist, pengaturan, dan ukuran jendela. Ada juga salinan kecil dari sampul album. Musikmu tidak diunggah ke mana pun.",
                        "Kalau pilihan untuk melanjutkan lagu terakhir menyala, Flow menyimpan antrean lokal dan posisinya. Kalau dimatikan, catatan itu dihapus saat Flow ditutup dengan normal.",
                        "Lagu yang sedang diputar bisa terlihat di menu tray dan kontrol media sistem, termasuk di layar kunci.",
                    ],
                },
                {
                    title: "Kalau Spotify disambungkan",
                    body: [
                        "Flow bicara langsung ke Spotify. Spotify menerima proses masukmu, apa yang kamu cari, permintaan koleksi dan sampul, dan perintah seperti putar dan jeda. Untuk itu berlaku [kebijakan privasi Spotify](spotifyPrivacy).",
                        "Izin masukmu disimpan di keychain sistem. Client ID, lokasi Soloist, dan nama perangkat ada di pengaturan. Isi koleksi Spotify hanya ada di memori dan hilang saat Flow ditutup.",
                    ],
                },
                {
                    title: "Yang disimpan Soloist",
                    body: [
                        "Soloist adalah program milik Spotify dan punya folder sendiri, isinya kunci, identitas perangkat, dan sesinya. Di Linux `~/.local/share/soloist`, di macOS `~/Library/Application Support/soloist`, di Windows `%LOCALAPPDATA%\\soloist\\data`.",
                    ],
                },
                {
                    title: "Menghapus semuanya",
                    body: [
                        "Keluar dari Spotify di Flow untuk menghapus izin masuk yang tersimpan. Cabut juga aksesnya di [halaman akun Spotify](access). Hapus folder Soloist kalau kamu mau sesinya ikut hilang.",
                        "Lalu tutup Flow dan hapus dua foldernya yang ada di tabel. Playlist dan pengaturan ikut terhapus. File musikmu tetap ada.",
                    ],
                },
                {
                    title: "Situs ini",
                    body: [
                        "Situs ini tidak memasang cookie dan tidak punya analitik. Situsnya ada di Cloudflare, dan unduhannya dari GitHub. Keduanya menerima alamat IP-mu, seperti situs lain pada umumnya.",
                    ],
                },
            ],
        },
        lost: {
            h1: "Tidak ada apa-apa di halaman ini",
            body: "Alamatnya mungkin sudah lama atau salah ketik.",
            home: "Ke halaman depan",
        },
        foot: {
            line: "Pemutar audio untuk Spotify dan file lokal.",
            trade: "Flow tidak dibuat, didukung, atau disponsori oleh Spotify. Spotify adalah merek dagang Spotify AB.",
            by: "Dibuat oleh Azvya",
            report: "Laporkan masalah",
            licence: "Lisensi MIT",
        },
    },
};
