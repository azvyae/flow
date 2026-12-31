// Every page as HTML.
import { COPY } from "./copy";
import { START, signal } from "./signal.js";
import {
    AZVYA,
    COMMANDS,
    FILES,
    html,
    LANGS,
    type Lang,
    link,
    NAMES,
    ORIGIN,
    other,
    PATHS,
    type PageKey,
    REDIRECT,
    REPO,
    rich,
    SOLOIST,
    shareImage,
    UPDATED,
} from "./site";
import { heroLine, signalLines } from "./wave.js";

export interface Assets {
    /** The served path of a file in src/assets. */
    url: (name: string) => string;
    /** Width and height of a picture of the app, or nothing while it has not been taken. */
    size: (picture: string) => [number, number] | undefined;
}

const PERSON = { "@type": "Person", name: "Azvya Erstevan", url: AZVYA.en };
const LINE =
    "M224 532C278 532 297 431 350 431S399 655 452 655 516 359 573 359 625 605 680 605 744 493 800 493";
/** The app's icon in two flat colours, for sizes where its shading is not seen. */
export const MARK = `<svg class="mark" viewBox="64 64 896 896" aria-hidden="true"><rect class="tile" x="64" y="64" width="896" height="896" rx="204"/><path d="${LINE}"/></svg>`;
const OUT =
    '<svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4v11m-5-4.5 5 5 5-5M5 20h14"/></svg>';
const CHECK =
    '<svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="m8 12.4 2.7 2.7L16 9.6"/></svg>';
const WARN =
    '<svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 7.6v5.2m0 3.4v.1"/></svg>';

const paragraphs = (body: string[], lang: Lang) => body.map((p) => `<p>${rich(p, lang)}</p>`).join("");
const code = (text: string, lang: Lang) =>
    `<div class="code"><pre tabindex="0"><code>${html(text)}</code></pre><button type="button" class="btn" data-copy="${html(text)}" data-done="${COPY[lang].copied}">${COPY[lang].copy}</button></div>`;

/** A picture of the app in the visitor's light or dark, or nothing while it has not been taken. */
function picture(name: string, alt: string, sizes: string, { size, url }: Assets, first = false): string {
    const wide = size(`${name}-light`);
    if (!wide) return "";
    const set = (theme: string) =>
        `${url(`pictures/${name}-${theme}-small.webp`)} ${Math.round(wide[0] / 2)}w, ${url(`pictures/${name}-${theme}.webp`)} ${wide[0]}w`;
    return `<picture class="shot"><source media="(prefers-color-scheme: dark)" srcset="${set("dark")}" sizes="${sizes}"><img src="${url(`pictures/${name}-light-small.webp`)}" srcset="${set("light")}" sizes="${sizes}" width="${wide[0] / 2}" height="${wide[1] / 2}" alt="${html(alt)}"${first ? ' fetchpriority="high"' : ' loading="lazy"'} decoding="async"></picture>`;
}

const getButton = (lang: Lang) =>
    `<a class="btn main" data-get="${html(COPY[lang].hero.getFor)}" href="${PATHS.download[lang]}">${OUT}<span>${html(COPY[lang].hero.get)}</span></a>`;

function hero(lang: Lang, assets: Assets): string {
    const t = COPY[lang].hero;
    return `<section class="hero"><div class="wrap"><h1>${html(t.h1)}</h1>
<div class="pitch"><p>${html(t.lead)}</p><div class="go">${getButton(lang)}<a class="btn" href="${REPO}">${html(t.source)}</a></div><p class="small">${rich(t.limit, lang)}</p></div></div>
<svg class="line" viewBox="0 0 2560 200" preserveAspectRatio="xMidYMid slice" aria-hidden="true"><path d="${heroLine(2560, 200)}"/></svg>
<div class="window">${picture("player", t.alt, "(max-width: 704px) 150vw, (max-width: 1280px) 94vw, 1180px", assets, true)}</div>
</section>`;
}

function signalPart(lang: Lang): string {
    const t = COPY[lang].signal;
    const { words } = signal(START);
    const when = (name: string, text: string, tag = "span") =>
        `<${tag} data-when="${name}"${words.has(name) ? "" : " hidden"}>${html(text)}</${tag}>`;
    const values = (start: string) =>
        Object.entries(t.values)
            .filter(([name]) => name.startsWith(start))
            .map(([name, text]) => when(name, text))
            .join("");
    const reasons = (...names: string[]) => names.map((n) => when(n, t.reasons[n], "p")).join("");
    const choice = (name: "source" | "device", options: string[]) =>
        `<fieldset class="segments"><legend>${html(t.controls[name])}</legend><div>${options.map((o) => `<label><input type="radio" name="${name}" value="${o}"${START[name] === o ? " checked" : ""}><span>${html(t.options[o])}</span></label>`).join("")}</div></fieldset>`;
    const toggle = (name: "exclusive" | "equalizer") =>
        `<label class="row"><span>${html(t.controls[name])}</span><input type="checkbox" role="switch" name="${name}"${START[name] ? " checked" : ""}></label>`;
    const [before, after] = signalLines(600, 200);
    return `<section class="signal wrap" id="signal"><div class="intro"><h2>${html(t.title)}</h2><p>${html(t.lead)}</p></div>
<div class="stage" aria-hidden="true"><svg viewBox="0 0 600 200" preserveAspectRatio="none"><path d="${before}"/></svg><div>${MARK}</div><svg viewBox="0 0 600 200" preserveAspectRatio="none"><path class="after" d="${after}"/></svg><span>${html(t.controls.before)}</span><span>${html(t.controls.after)}</span></div>
<div class="bench"><form class="controls">${choice("source", ["flac", "mp3", "spotify"])}${choice("device", ["dac", "speakers", "bluetooth"])}
<fieldset class="rows"><legend>${html(t.controls.settings)}</legend>${toggle("exclusive")}<label class="row"><span>${html(t.controls.volume)}</span><output>${START.volume}%</output><input type="range" name="volume" min="20" max="100" step="1" value="${START.volume}"></label>${toggle("equalizer")}</fieldset></form>
<div class="panel"><h3>${html(t.heads.path)}</h3>
<div aria-live="polite"><div class="verdict" data-when="perfect">${CHECK}<b>${html(t.verdict.perfect)}</b></div><div class="verdict changed" data-when="changed" hidden>${WARN}<b>${html(t.verdict.changed)}</b></div><p class="why">${values("verdict-")}</p></div>
<ol><li><b>${html(t.heads.source)}</b><p>${values("source-")}</p>${reasons("lossy", "limit")}</li>
<li><b>${html(t.heads.sent)}</b><p>${values("out-")} · ${values("mode-")}</p>${reasons("resampled-flac", "resampled", "volume", "equalizer", "equalizer-spotify")}</li>
<li><b>${["dac", "speakers", "bluetooth"].map((d) => when(`device-${d}`, t.options[d])).join("")}</b><p>${values("device-")}</p>${reasons("shared", "bluetooth")}</li></ol>
<p class="small">${html(t.note)}</p></div></div></section>`;
}

function home(lang: Lang, assets: Assets): string {
    const t = COPY[lang];
    const shot = "(max-width: 1280px) 94vw, 1180px";
    const equalizer = picture("equalizer", t.equalizer.alt, "(max-width: 900px) 94vw, 720px", assets);
    return `${hero(lang, assets)}
${signalPart(lang)}
<section class="limit" id="spotify"><div class="wrap"><h2>${html(t.spotify.title)}</h2>
<div>${paragraphs(t.spotify.body, lang)}</div>
<div><h3>${html(t.spotify.needTitle)}</h3><ul>${t.spotify.needs.map((n) => `<li>${html(n)}</li>`).join("")}</ul><a class="btn" href="${PATHS.setup[lang]}">${html(t.spotify.guide)}</a></div></div></section>
<section class="works wrap"><h2>${html(t.table.title)}</h2>
<table><thead><tr><td></td><th scope="col">${html(t.table.local)}</th><th scope="col">${html(t.table.spotify)}</th></tr></thead>
<tbody>${t.table.rows
        .map(
            ([name, local, spotify]) =>
                `<tr><th scope="row">${html(name)}</th>${spotify ? `<td data-for="${html(t.table.local)}">${html(local)}</td><td data-for="${html(t.table.spotify)}">${html(spotify)}</td>` : `<td colspan="2">${html(local)}</td>`}</tr>`,
        )
        .join("")}</tbody></table>
<div class="untested"><h3>${html(t.untested.title)}</h3><p>${rich(t.untested.body, lang)}</p></div></section>
<section class="sound wrap${equalizer ? " pictured" : ""}"><div><h2>${html(t.equalizer.title)}</h2><div>${paragraphs(t.equalizer.body, lang)}</div></div>${equalizer}</section>
<section class="library wrap"><div><h2>${html(t.library.title)}</h2>${paragraphs(t.library.body, lang)}</div>
${picture("library", t.library.altLibrary, shot, assets)}${picture("songs", t.library.altSongs, "(max-width: 704px) 94vw, 640px", assets)}</section>
<section class="quiet wrap"><h2>${html(t.quiet.title)}</h2><dl>${t.quiet.items.map(([name, text]) => `<div><dt>${html(name)}</dt><dd>${html(text)}</dd></div>`).join("")}</dl></section>
<section class="close"><div class="wrap"><div><h2>${html(t.close.title)}</h2><p>${rich(t.close.body, lang)}</p></div>${getButton(lang)}</div></section>`;
}

const slug = (n: number) => `step-${n + 1}`;

function setup(lang: Lang): string {
    const t = COPY[lang].setup;
    const files = `<table class="files"><tbody>${(["windows", "macos", "linux"] as const).map((s) => `<tr><th scope="row">${html(t.systems[s])}</th><td><code>${SOLOIST[s]}</code></td></tr>`).join("")}</tbody></table>`;
    return `<div class="read wrap"><header><h1>${html(t.h1)}</h1><p>${html(t.lead)}</p></header>
<nav class="steps" aria-label="${html(t.stepsTitle)}"><ol>${t.steps.map((s, i) => `<li><a href="#${slug(i)}">${html(s.title)}</a></li>`).join("")}</ol></nav>
<div class="text"><section class="before"><h2>${html(t.beforeTitle)}</h2><ul>${t.before.map((b) => `<li>${rich(b, lang)}</li>`).join("")}</ul></section>
<h2 class="over">${html(t.stepsTitle)}</h2><ol class="guide">${t.steps
        .map((s, i) => {
            const parts = s.body.map((p) => `<p>${rich(p, lang)}</p>`);
            if (s.address) parts.push(code(REDIRECT, lang), `<p>${html(t.save)}</p>`);
            if (s.files) parts.splice(1, 0, files);
            return `<li id="${slug(i)}"><h3>${html(s.title)}</h3>${parts.join("")}</li>`;
        })
        .join("")}</ol>
<section><h2>${html(t.afterTitle)}</h2>${t.after.map((e) => `<h3>${html(e.title)}</h3>${paragraphs(e.body, lang)}`).join("")}</section>
<section><h2>${html(t.troubleTitle)}</h2>${t.trouble.map((e) => `<details><summary>${html(e.title)}</summary>${paragraphs(e.body, lang)}</details>`).join("")}</section></div></div>`;
}

function download(lang: Lang): string {
    const t = COPY[lang].download;
    const file = (key: keyof typeof FILES, main = true) =>
        `<a class="btn${main ? " blue" : ""}" href="${FILES[key]}">${OUT}<span>${FILES[key].split("/").at(-1)}</span></a>`;
    const steps = (items: string[]) => `<ol>${items.map((s) => `<li>${rich(s, lang)}</li>`).join("")}</ol>`;
    const system = (key: "linux" | "macos" | "windows", name: string, main: string) =>
        `<section class="system" id="${key}"><header><h2>${name}</h2><p>${html(t.systems[key].needs)}</p></header><div>${main}</div></section>`;
    return `<div class="wrap downloads"><header class="top-text"><h1>${html(t.h1)}</h1><p>${rich(t.lead, lang)}</p></header>
${system("windows", "Windows", `${file("windows")}<h3>${html(t.first)}</h3>${steps(t.windows.steps)}`)}
${system("macos", "macOS", `${file("macos")}<h3>${html(t.first)}</h3>${steps(t.macos.steps)}<p>${html(t.macos.terminal)}</p>${code(COMMANDS.macos, lang)}`)}
${system("linux", "Linux", `${(["deb", "rpm", "appimage"] as const).map((k) => `<div class="kind"><h3>${html(t.linux[k])}</h3>${file(k)}${code(COMMANDS[k], lang)}</div>`).join("")}<p>${html(t.linux.note)}</p>`)}
<section class="system plain"><header><h2>${html(t.nextTitle)}</h2></header><div><p>${rich(t.next, lang)}</p><p>${rich(t.untested, lang)}</p></div></section></div>`;
}

const PLACES: [string, string, string][] = [
    ["Linux", "~/.config/flow", "~/.cache/flow"],
    ["macOS", "~/Library/Application Support/flow", "~/Library/Caches/flow"],
    ["Windows", "%APPDATA%\\flow", "%LOCALAPPDATA%\\flow"],
];

function privacy(lang: Lang): string {
    const t = COPY[lang].privacy;
    const folders = `<h3>${html(t.placesTitle)}</h3><div class="scroll" tabindex="0" role="group" aria-label="${html(t.placesTitle)}"><table class="files"><thead><tr>${t.places.map((p) => `<th scope="col">${html(p)}</th>`).join("")}</tr></thead><tbody>${PLACES.map(([system, ...paths]) => `<tr><th scope="row">${system}</th>${paths.map((p) => `<td><code>${html(p)}</code></td>`).join("")}</tr>`).join("")}</tbody></table></div>`;
    return `<div class="read plain wrap"><header><h1>${html(t.h1)}</h1><p>${html(t.lead)}</p></header>
<div class="text">${t.parts
        .map(
            (part, i) =>
                `<section${i === 2 ? ' id="soloist"' : ""}><h2>${html(part.title)}</h2>${paragraphs(part.body, lang)}${i ? "" : folders}</section>`,
        )
        .join("")}</div></div>`;
}

interface Page {
    lang: Lang;
    kind: PageKey | "lost";
    main: string;
    data?: object;
}

function document({ lang, kind, main, data }: Page, { url }: Assets): string {
    const t = COPY[lang];
    const { title, description } = t.pages[kind];
    const lost = kind === "lost";
    const there = PATHS[lost ? "home" : kind][other(lang)];
    const search = lost
        ? '<meta name="robots" content="noindex">'
        : `<link rel="canonical" href="${link(kind, lang)}">
${LANGS.map((l) => `<link rel="alternate" hreflang="${l}" href="${link(kind, l)}">\n`).join("")}<link rel="alternate" hreflang="x-default" href="${link(kind, "en")}">
<meta property="og:type" content="website">
<meta property="og:site_name" content="Flow">
<meta property="og:locale" content="${lang === "id" ? "id_ID" : "en_US"}">
<meta property="og:title" content="${html(title)}">
<meta property="og:description" content="${html(description)}">
<meta property="og:url" content="${link(kind, lang)}">
<meta property="og:image" content="${ORIGIN}${shareImage(kind, lang)}">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:image:alt" content="${html(title)}">
<meta name="twitter:card" content="summary_large_image">`;
    const facts = data
        ? `\n<script type="application/ld+json">${JSON.stringify({ "@context": "https://schema.org", ...data }).replaceAll("<", "\\u003c")}</script>`
        : "";
    const anchor = (key: PageKey) =>
        `<a href="${PATHS[key][lang]}"${key === kind ? ' aria-current="page"' : ""}>${html(t.nav[key])}</a>`;
    const tongue = `<a href="${there}" hreflang="${other(lang)}" lang="${other(lang)}">${NAMES[other(lang)]}</a>`;
    return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${html(title)}</title>
<meta name="description" content="${html(description)}">
<meta name="color-scheme" content="light dark">
<meta name="theme-color" media="(prefers-color-scheme: light)" content="${kind === "home" ? "#232a55" : "#ffffff"}">
<meta name="theme-color" media="(prefers-color-scheme: dark)" content="${kind === "home" ? "#232a55" : "#1e1e1e"}">
${search}
<link rel="icon" type="image/svg+xml" href="${url("icon.svg")}">
<link rel="preload" href="${url("madefor.woff2")}" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="${url("styles.css")}">
<script type="module" src="${url("main.js")}"></script>${facts}
</head>
<body class="${kind}">
<a class="skip" href="#main">${html(t.skip)}</a>
<header class="bar"><div class="wrap"><a class="brand" href="${PATHS.home[lang]}">${MARK}Flow</a>
<nav aria-label="${html(t.menu)}">${anchor("setup")}${anchor("download")}<a class="wide" href="${REPO}">GitHub</a></nav>
<a class="tongue" href="${there}" hreflang="${other(lang)}" lang="${other(lang)}" title="${NAMES[other(lang)]}">${other(lang).toUpperCase()}</a></div></header>
<main id="main">
${main}
</main>
<footer class="end"><div class="wrap"><div><a class="brand" href="${PATHS.home[lang]}">${MARK}Flow</a><p>${html(t.foot.line)}</p></div>
<ul>${(["setup", "download", "privacy"] as const).map((k) => `<li>${anchor(k)}</li>`).join("")}</ul>
<ul><li><a href="${REPO}">GitHub</a></li><li><a href="${REPO}/issues">${html(t.foot.report)}</a></li><li><a href="${REPO}/blob/main/LICENSE">${html(t.foot.licence)}</a></li></ul>
<ul><li>${tongue}</li><li><a href="${AZVYA[lang]}">${html(t.foot.by)}</a></li></ul>
<p class="small">${html(t.foot.trade)}</p></div></footer>
</body>
</html>
`;
}

export function corePage(key: PageKey, lang: Lang, assets: Assets): string {
    const main = {
        home: () => home(lang, assets),
        setup: () => setup(lang),
        download: () => download(lang),
        privacy: () => privacy(lang),
    }[key]();
    const data =
        key === "home" || key === "download"
            ? {
                  "@type": "SoftwareApplication",
                  name: "Flow",
                  alternateName: COPY[lang].pages.home.title,
                  description: COPY[lang].pages.home.description,
                  applicationCategory: "MultimediaApplication",
                  operatingSystem: "Linux, macOS, Windows",
                  url: link("home", lang),
                  downloadUrl: link("download", lang),
                  license: `${REPO}/blob/main/LICENSE`,
                  isAccessibleForFree: true,
                  offers: { "@type": "Offer", price: 0, priceCurrency: "USD" },
                  dateModified: UPDATED,
                  author: PERSON,
              }
            : undefined;
    return document({ lang, kind: key, main, data }, assets);
}

export function lostPage(lang: Lang, assets: Assets): string {
    const t = COPY[lang].lost;
    return document(
        {
            lang,
            kind: "lost",
            main: `<div class="wrap nothing"><h1>${html(t.h1)}</h1><p>${html(t.body)}</p><a class="btn blue" href="${PATHS.home[lang]}">${html(t.home)}</a><svg viewBox="0 0 1200 40" preserveAspectRatio="none" aria-hidden="true"><path d="M0 20H1200"/></svg></div>`,
        },
        assets,
    );
}
