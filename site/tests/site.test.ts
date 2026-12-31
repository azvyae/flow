import { expect, test } from "bun:test";
import { render } from "../scripts/build";
import { COPY } from "../src/copy";
import { START, signal } from "../src/signal.js";
import {
    FILES,
    fileOf,
    LANGS,
    LINKS,
    ORIGIN,
    other,
    PAGES,
    PATHS,
    REDIRECT,
    REPO,
    shareImage,
} from "../src/site";
import { signalLines } from "../src/wave.js";

const files = await render();
const read = (path: string) => String(files.get(path));
const repo = (path: string) => Bun.file(`${import.meta.dir}/../../${path}`).text();
const pages = LANGS.flatMap((lang) =>
    PAGES.map((key) => ({
        lang,
        key,
        path: PATHS[key][lang] as string,
        html: read(fileOf(PATHS[key][lang])),
        ...COPY[lang].pages[key],
    })),
);

test("every page has one heading, its own title and description, and names its twin", () => {
    for (const field of ["title", "description"] as const)
        expect(new Set(pages.map((p) => p[field])).size).toBe(pages.length);
    for (const { lang, key, path, title, description, html } of pages) {
        expect(html.match(/<h1/g)?.length, path).toBe(1);
        expect(title.length, path).toBeLessThanOrEqual(60);
        expect(description.length, path).toBeGreaterThanOrEqual(120);
        expect(description.length, path).toBeLessThanOrEqual(160);
        expect(html).toContain(`<link rel="canonical" href="${ORIGIN}${path}">`);
        expect(html).toContain(`hreflang="${other(lang)}" href="${ORIGIN}${PATHS[key][other(lang)]}"`);
        expect(files.has(shareImage(key, lang)), `share image of ${path}`).toBe(true);
    }
});

test("every link, file and place on a page exists", () => {
    const all = [
        ...pages,
        ...LANGS.map((l) => ({ path: `404 ${l}`, html: read(`${PATHS.home[l]}404.html`) })),
    ];
    for (const { path, html } of all) {
        for (const [, to, hash] of html.matchAll(/(?:href|src)="(\/[^"#]*)#?([^"]*)"/g)) {
            const file = files.has(to) ? to : fileOf(to);
            expect(files.has(file), `${path} -> ${to}`).toBe(true);
            if (hash) expect(read(file), `${path} -> ${to}#${hash}`).toContain(`id="${hash}"`);
        }
        for (const [, set] of html.matchAll(/srcset="([^"]+)"/g))
            for (const part of set.split(", ")) expect(files.has(part.split(" ")[0]), part).toBe(true);
        expect(html, path).not.toMatch(/\]\(|\*\*/); // markup of the copy that was not turned into HTML
    }
});

test("nothing on a page breaks its own content policy", () => {
    for (const { path, html } of pages) {
        expect(html, path).not.toMatch(/ style=| on[a-z]+="|<style/);
        for (const [, kind] of html.matchAll(/<script([^>]*)>/g)) expect(kind).toMatch(/src="\/|ld\+json/);
    }
    const loose = read("/_headers")
        .split("\n\n")
        .filter((block) => block.includes("unsafe"));
    expect(loose.map((block) => block.trim().split("\n")[0])).toEqual(["/sitemap.xml", "/en/sitemap.xml"]);
});

test("each language has its own sitemap, and robots.txt lists both", () => {
    for (const lang of LANGS) {
        const file = `${PATHS.home[lang]}sitemap.xml`;
        expect([...read(file).matchAll(/<loc>([^<]+)/g)].map((m) => m[1])).toEqual(
            pages.filter((p) => p.lang === lang).map((p) => ORIGIN + p.path),
        );
        expect(read("/robots.txt")).toContain(`Sitemap: ${ORIGIN}${file}\n`);
    }
});

test("the downloads are the files the release workflow publishes", async () => {
    const workflow = await repo(".github/workflows/release.yml");
    for (const file of Object.values(FILES)) {
        expect(file).toStartWith(`${REPO}/releases/latest/download/`);
        expect(workflow).toContain(file.split("/").at(-1) ?? "");
        for (const lang of LANGS) expect(read(fileOf(PATHS.download[lang]))).toContain(`href="${file}"`);
    }
});

test("the Spotify guide uses the addresses and the labels of the app", async () => {
    const app = (
        await Promise.all(["spotify.go", "spotify_setup.go", "shell.go"].map((f) => repo(`internal/ui/${f}`)))
    ).join("");
    for (const address of [REDIRECT, LINKS.dashboard, LINKS.soloist]) expect(app).toContain(`"${address}"`);
    // Words of Spotify's own pages, and of the text around the labels.
    const others = /^(Redirect URIs|Client ID|User Management|Flow|Spotify Premium|160 kbps)$/;
    for (const lang of LANGS)
        for (const { body } of [...COPY[lang].setup.steps, ...COPY[lang].setup.trouble])
            for (const [, label] of body.join(" ").matchAll(/\*\*([^*]+)\*\*/g))
                if (!others.test(label)) expect(app, label).toContain(`"${label}"`);
});

test("the limit of 160 kbps is on the home page and in the guide, with its source", () => {
    for (const lang of LANGS)
        for (const key of ["home", "setup"] as const) {
            const html = read(fileOf(PATHS[key][lang]));
            expect(html).toContain("160 kbps");
            expect(html).toContain(`href="${LINKS.limit}"`);
        }
    for (const { html, path } of pages)
        expect(html, path).toContain(COPY[path.startsWith("/en/") ? "en" : "id"].foot.trade);
});

test("the signal path says bit-perfect only when nothing changes the samples", () => {
    expect(signal(START).perfect).toBe(true);
    const changes = {
        lossy: { source: "mp3" },
        limit: { source: "spotify" },
        "resampled-flac": { device: "speakers" },
        volume: { volume: 60 },
        equalizer: { equalizer: true },
        shared: { exclusive: false },
        bluetooth: { device: "bluetooth" },
    };
    for (const [reason, change] of Object.entries(changes)) {
        const now = signal({ ...START, ...change });
        expect(now.perfect, reason).toBe(false);
        expect(now.reasons).toEqual([reason]);
    }
});

test("the page has words for everything the signal path can say", () => {
    for (const { html } of pages.filter((p) => p.key === "home"))
        for (const source of ["flac", "mp3", "spotify"])
            for (const device of ["dac", "speakers", "bluetooth"])
                for (const on of [true, false])
                    for (const word of signal({
                        source,
                        device,
                        exclusive: on,
                        equalizer: on,
                        volume: on ? 100 : 50,
                    }).words)
                        expect(html).toContain(`data-when="${word}"`);
});

test("the line after Flow is the line before it until something changes it", () => {
    const [before, after] = signalLines(600, 200);
    expect(after).toBe(before);
    const [quietBefore, quiet] = signalLines(600, 200, { volume: 0.5, detail: 1, bass: 0, steps: 0 });
    expect(quietBefore).toBe(before);
    expect(quiet).not.toBe(before);
});

test("a picture of the app comes in light and dark", () => {
    const names = [...files.keys()]
        .filter((f) => f.startsWith("/assets/pictures/"))
        .map((f) => f.slice(17).replace(/\.\w{8}\.webp$/, ""));
    for (const name of ["player", "library", "songs"]) expect(names).toContain(`${name}-light`);
    for (const name of names)
        expect(names, name).toContain(name.replace(/light|dark/, (t) => (t === "light" ? "dark" : "light")));
});

test("the icon is the app's own", async () => {
    expect(await Bun.file(`${import.meta.dir}/../src/assets/icon.svg`).text()).toBe(
        await repo("build/appicon.svg"),
    );
});

test("both languages fill the same slots, without em or en dashes", () => {
    const shape = (value: unknown): unknown =>
        Array.isArray(value)
            ? value.map(shape)
            : value && typeof value === "object"
              ? Object.fromEntries(Object.entries(value).map(([k, v]) => [k, shape(v)]))
              : typeof value;
    expect(shape(COPY.id)).toEqual(shape(COPY.en));
    expect(JSON.stringify(COPY)).not.toMatch(/[—–]/);
});
