# flow-web · AGENTS.md

The site of Flow at flow.azvya.dev. Static pages: no server code, no cookies, no analytics. Facts are in `PRODUCT.md`, the look in `DESIGN.md`. The app's own rules are in `../AGENTS.md`.

## Where things are

| Path | Holds |
| --- | --- |
| `src/copy.ts` | Every sentence, per slot, in `id` and `en` |
| `src/site.ts` | Addresses, release files, install commands, links to others |
| `src/page.ts` | The pages: home, Spotify setup, download, privacy, 404 |
| `src/signal.js` | What the signal path on the home page says for a choice. Follows `../internal/audio/player.go` and `../internal/ui/signal.go` |
| `src/wave.js` | The line of the icon as a function: hero, signal path, share images |
| `src/main.js` | Copy buttons, the visitor's system, the signal path, the list of steps |
| `src/motion/` | Copied unchanged from the `smooth-animation` skill |
| `src/assets/` | Font with its licence, the app's icon, `pictures/` of the app, `og/` share images |
| `scripts/` | `build.ts` (`render()`), `dev.ts`, `og.ts`, `pictures.sh` with `pictures_test.go.txt` |

## Commands

- `bun install`, `bun run dev` (port 4189), `bun test`, `bun run lint`, `bun run format`, `bun run build`.
- `bun run pictures` takes new pictures of the app from the code as it is and puts them on the site. `scripts/pictures.sh <folder>` uses PNG files from a folder instead.
- `bun scripts/og.ts` after a title, the headline or the `player` picture changed. Needs google-chrome and ffmpeg.
- Deploying is the owner's decision.

## Pictures

Four names, each as `<name>-light.png` and `<name>-dark.png`, two pixels per point: `player` (hero), `library`, `songs`, `equalizer`. They are stored as WebP in `src/assets/pictures/`, whole and at half size. Only local music with invented albums. No Spotify artwork, and no Spotify logo in view (the many playlists in the fixture push it out of the sidebar).

## Copy

- Claim only what is in the repository. The limit of 160 kbps stays on the home page and in the guide until Spotify lifts it (<https://github.com/spotify/soloist/issues/3>). Never lossless or offline Spotify.
- Lossless and bit-perfect are for local files. LDAC is Linux only. The equalizer is for local files everywhere and for Spotify on Linux only. Crossfade is for local files.
- What nobody has tried yet stays listed under the table until someone has.
- Spotify's name in text only: no logo, no green, no layout like theirs. The sentence in the footer stays on every page.
- Labels of the app are written as the app writes them, in English, in `**bold**`. A test looks them up in `../internal/ui`.
- Plain and concrete. No em or en dashes, no bragging, no invented numbers, users or quotes. Indonesian uses "kamu" and stays casual without slang.
- Both languages keep the same slots. No sentence goes into a template.

## Rules

- The CSP allows only files from this origin: no inline script or style, no CDN.
- A page is complete without JavaScript and still with reduced motion. Lighthouse stays at 100.
- Tests check behaviour, never looks.
- `AGENTS.md` only.
