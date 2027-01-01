// Addresses, release files, and which page lives where in each language.
export const ORIGIN = "https://flow.azvya.dev";
export const REPO = "https://github.com/azvyae/flow";
export const LANGS = ["id", "en"] as const;
export type Lang = (typeof LANGS)[number];
export const other = (lang: Lang): Lang => (lang === "id" ? "en" : "id");
export const NAMES: Record<Lang, string> = { id: "Bahasa Indonesia", en: "English" };
export const AZVYA: Record<Lang, string> = { id: "https://azvya.dev/", en: "https://azvya.dev/en" };

export const PATHS = {
    home: { id: "/", en: "/en/" },
    setup: { id: "/pasang-spotify", en: "/en/spotify-setup" },
    download: { id: "/unduh", en: "/en/download" },
    privacy: { id: "/privasi", en: "/en/privacy" },
} as const satisfies Record<string, Record<Lang, string>>;
export type PageKey = keyof typeof PATHS;
export const PAGES = Object.keys(PATHS) as PageKey[];
export const link = (key: PageKey, lang: Lang) => ORIGIN + PATHS[key][lang];

/** The files of a release. GitHub sends these addresses on to the newest one. */
const latest = (name: string) => `${REPO}/releases/latest/download/${name}`;
export const FILES = {
    deb: latest("Flow-linux-amd64.deb"),
    rpm: latest("Flow-linux-x86_64.rpm"),
    appimage: latest("Flow-linux-x86_64.AppImage"),
    macos: latest("Flow-macos.dmg"),
    windows: latest("Flow-windows-setup.exe"),
};
export const COMMANDS = {
    deb: "sudo apt install ./Flow-linux-amd64.deb",
    rpm: "sudo dnf install ./Flow-linux-x86_64.rpm",
    appimage: "chmod +x Flow-linux-x86_64.AppImage\n./Flow-linux-x86_64.AppImage",
    macos: "xattr -dr com.apple.quarantine /Applications/Flow.app",
};

/** Pages of others that the text links to, by the name used in `[words](name)`. */
export const LINKS = {
    dashboard: "https://developer.spotify.com/dashboard",
    create: "https://developer.spotify.com/dashboard/create",
    key: "https://developer.spotify.com/dashboard/soloist",
    soloist: "https://developer.spotify.com/documentation/soloist/reference/downloads-and-updates",
    limit: "https://github.com/spotify/soloist/issues/3",
    access: "https://www.spotify.com/account/apps/",
    webplayer: "https://open.spotify.com/",
    spotifyPrivacy: "https://www.spotify.com/legal/privacy-policy/",
    release: `${REPO}/releases/latest`,
    source: REPO,
    issues: `${REPO}/issues`,
    licence: `${REPO}/blob/main/LICENSE`,
} as const;
/** The address Spotify sends the browser back to, as Flow copies it. */
export const REDIRECT = "http://127.0.0.1:19836/callback";
/** The downloads of Soloist, by the names on Spotify's page. */
export const SOLOIST = {
    windows: "soloist_release_windows_x86_64.zip",
    macos: "soloist_release_osx_arm64.tar.gz",
    linux: "soloist_release_x86_64.tar.gz",
};

/** Day the pages last changed in substance. */
export const UPDATED = "2027-01-01";

/** Where the file of an address is written. */
export const fileOf = (path: string) => (path.endsWith("/") ? `${path}index.html` : `${path}.html`);
export const shareImage = (key: PageKey, lang: Lang) => `/og/${lang}-${key}.jpg`;

export const html = (text: string) =>
    text.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
/** Text as HTML: `code`, **a label in the app** and [words](a name in LINKS or PATHS). */
export const rich = (text: string, lang: Lang) =>
    html(text)
        .replace(/`([^`]+)`/g, "<code>$1</code>")
        .replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>")
        .replace(/\[([^\]]+)\]\((\w+)(#[\w-]+)?\)/g, (_, words, name, hash = "") => {
            const to =
                name in PATHS ? PATHS[name as PageKey][lang] + hash : LINKS[name as keyof typeof LINKS];
            if (!to) throw new Error(`No link named ${name}`);
            return `<a href="${to}">${words}</a>`;
        });
