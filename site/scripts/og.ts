// Draws the share image of every page into src/assets/og. Run it after a title, the headline or a picture changed:
//   bun scripts/og.ts     (needs google-chrome and ffmpeg)
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { $ } from "bun";
import { COPY } from "../src/copy";
import { MARK } from "../src/page";
import { html, LANGS, PAGES, shareImage } from "../src/site";
import { heroLine } from "../src/wave.js";

const ASSETS = join(import.meta.dir, "../src/assets");
const work = mkdtempSync(join(process.env.OG_WORK ?? tmpdir(), "flow-og-"));
mkdirSync(join(ASSETS, "og"), { recursive: true });
const data = (name: string, type: string) =>
    `data:${type};base64,${readFileSync(join(ASSETS, name)).toString("base64")}`;
const style = `@font-face{font-family:M;src:url(${data("madefor.woff2", "font/woff2")});font-weight:400 800}
body{margin:0;width:1200px;height:630px;background:#232a55;color:#f7f3ee;font-family:M;position:relative;overflow:hidden}
b{position:absolute;left:64px;top:52px;display:flex;align-items:center;gap:18px;font-size:40px;font-weight:720;letter-spacing:-.02em}
.mark{width:60px}.mark .tile{fill:#3a4482}.mark path{fill:none;stroke:#fcc6a0;stroke-width:64;stroke-linecap:round;stroke-linejoin:round}
h1{position:absolute;left:64px;margin:0;font-weight:720;line-height:1.06;letter-spacing:-.032em;text-wrap:balance}
.line{position:absolute;left:0;width:1200px;height:160px}.line path{fill:none;stroke:#fbbd96;stroke-width:9}
img{position:absolute;left:64px;top:404px;width:1072px;border-radius:12px;box-shadow:0 20px 60px #0008}`;
const line = (top: number) =>
    `<svg class="line" style="top:${top}px" viewBox="0 0 1200 160"><path d="${heroLine(1200, 160)}"/></svg>`;

for (const lang of LANGS)
    for (const key of PAGES) {
        const t = COPY[lang];
        const home = key === "home";
        const title = home ? t.hero.h1 : t.pages[key].title;
        const file = join(work, `${lang}-${key}`);
        writeFileSync(
            `${file}.html`,
            `<!doctype html><meta charset="utf-8"><style>${style}</style><b>${MARK}Flow</b><h1 style="top:${home ? 148 : 160}px;width:1072px;font-size:${home ? 82 : 88}px">${html(title)}</h1>${line(home ? 330 : 468)}${home ? `<img src="${data("pictures/player-light.webp", "image/webp")}">` : ""}`,
        );
        await $`google-chrome --headless=new --user-data-dir=${work}/chrome --hide-scrollbars --window-size=1200,630 --screenshot=${file}.png file://${file}.html`.quiet();
        await $`ffmpeg -y -loglevel error -i ${file}.png -q:v 3 ${join(ASSETS, shareImage(key, lang))}`;
    }
rmSync(work, { force: true, recursive: true });
