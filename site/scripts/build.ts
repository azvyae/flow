// Writes the whole site into ./build: pages, hashed assets, sitemaps, robots and headers.
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, extname, join } from "node:path";
import { COPY } from "../src/copy";
import { type Assets, corePage, lostPage } from "../src/page";
import {
    FILES,
    fileOf,
    LANGS,
    LINKS,
    link,
    NAMES,
    ORIGIN,
    PAGES,
    PATHS,
    REPO,
    shareImage,
    UPDATED,
} from "../src/site";

const SITE = join(import.meta.dir, "..");
const read = (path: string) => readFileSync(join(SITE, path));

// Chrome styles an XML file with inline CSS of its own, so the sitemaps need a policy that allows it and its small arrows.
const SITEMAP_POLICY = `  ! Content-Security-Policy
  Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`;
const HEADERS = `/*
  Strict-Transport-Security: max-age=31536000; includeSubDomains
  X-Content-Type-Options: nosniff
  X-Frame-Options: DENY
  Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'
  Referrer-Policy: strict-origin-when-cross-origin
  Permissions-Policy: camera=(), geolocation=(), microphone=(), payment=()

/assets/*
  Cache-Control: public, max-age=31536000, immutable

/sitemap.xml
${SITEMAP_POLICY}

/en/sitemap.xml
${SITEMAP_POLICY}
`;

/** The site in a few lines, for programs that read rather than look. */
const overview = () =>
    `# Flow\n\n> ${COPY.en.pages.home.description}\n${LANGS.map(
        (lang) =>
            `\n## ${NAMES[lang]}\n\n${PAGES.map((k) => `- [${COPY[lang].pages[k].title}](${link(k, lang)}): ${COPY[lang].pages[k].description}`).join("\n")}\n`,
    ).join(
        "",
    )}\n## Limits\n\n- Spotify plays at up to 160 kbps for now, a limit set by Spotify: ${LINKS.limit}\n- Lossless and bit-perfect playback are for local files.\n- The equalizer works for local files on every system, and for Spotify on Linux only. Crossfade is for local files only.\n- ${COPY.en.foot.trade}\n\n## Downloads\n\n${Object.values(
        FILES,
    )
        .map((f) => `- ${f}`)
        .join("\n")}\n\n## Source\n\n- [GitHub](${REPO}): MIT\n`;

/** Width and height of a WebP file, from its header. */
function webpSize(data: Buffer): [number, number] {
    const kind = data.toString("latin1", 12, 16);
    if (kind === "VP8 ") return [data.readUInt16LE(26) & 0x3fff, data.readUInt16LE(28) & 0x3fff];
    if (kind === "VP8X") return [data.readUIntLE(24, 3) + 1, data.readUIntLE(27, 3) + 1];
    const bits = data.readUInt32LE(21); // VP8L
    return [(bits & 0x3fff) + 1, ((bits >> 14) & 0x3fff) + 1];
}

/** The whole site, as the path of each file and what is in it. */
export async function render(): Promise<Map<string, string | Uint8Array>> {
    const files = new Map<string, string | Uint8Array>();
    const served = new Map<string, string>();
    const publish = (name: string, data: string | Uint8Array) => {
        const ext = extname(name);
        const hash = new Bun.CryptoHasher("sha256").update(data).digest("hex").slice(0, 8);
        const path = `/assets/${name.slice(0, -ext.length)}.${hash}${ext}`;
        files.set(path, data);
        served.set(name, path);
    };
    const url = (name: string) => {
        const path = served.get(name);
        if (!path) throw new Error(`No asset named ${name}`);
        return path;
    };
    const sizes = new Map<string, [number, number]>();
    for (const name of readdirSync(join(SITE, "src/assets/pictures"))) {
        if (!name.endsWith(".webp")) continue;
        const data = read(`src/assets/pictures/${name}`);
        publish(`pictures/${name}`, data);
        sizes.set(name.slice(0, -5), webpSize(data));
    }
    publish("madefor.woff2", read("src/assets/madefor.woff2"));
    publish("icon.svg", read("src/assets/icon.svg"));
    publish(
        "styles.css",
        read("src/styles.css")
            .toString()
            .replace(/[\w-]+\.woff2/g, url),
    );
    const { outputs } = await Bun.build({
        entrypoints: [join(SITE, "src/main.js")],
        minify: true,
        target: "browser",
    });
    publish("main.js", await outputs[0].text());

    const assets: Assets = { url, size: (name) => sizes.get(name) };
    for (const lang of LANGS) {
        for (const key of PAGES) {
            files.set(fileOf(PATHS[key][lang]), corePage(key, lang, assets));
            const image = shareImage(key, lang);
            if (existsSync(join(SITE, "src/assets", image))) files.set(image, read(`src/assets${image}`));
        }
        files.set(`${PATHS.home[lang]}404.html`, lostPage(lang, assets));
        // One sitemap per language, like the other azvya.dev sites.
        files.set(
            `${PATHS.home[lang]}sitemap.xml`,
            `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">${PAGES.map((key) => `<url><loc>${link(key, lang)}</loc><lastmod>${UPDATED}</lastmod></url>`).join("")}</urlset>\n`,
        );
    }
    files.set("/llms.txt", overview());
    files.set(
        "/robots.txt",
        `User-agent: *\nAllow: /\n\nSitemap: ${ORIGIN}/sitemap.xml\nSitemap: ${ORIGIN}/en/sitemap.xml\n`,
    );
    files.set("/_headers", HEADERS);
    return files;
}

if (import.meta.main) {
    const out = join(SITE, "build");
    rmSync(out, { force: true, recursive: true });
    for (const [path, data] of await render()) {
        mkdirSync(dirname(join(out, path)), { recursive: true });
        writeFileSync(join(out, path), data);
    }
    console.log("Built ./build");
}
