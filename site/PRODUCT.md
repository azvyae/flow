# Product

<!-- impeccable:product-schema 1 -->

Inferred from the owner's written brief of 31 December 2026, `../README.md` and `../docs/`; no interview was held.

## Platform

web

## Stack

Static HTML rendered by a Bun script, hand written CSS, a few kilobytes of JavaScript with exact springs. No framework.

## Users

People with a folder of music files who care about how it sounds, and people with Spotify Premium who want one light player for both. Many have never seen a developer dashboard. Linux users first, then Windows and macOS.

## Product Purpose

Flow is a free, open-source (MIT) desktop player for local files and Spotify, written in Go. The site shows what it does with the sound, gets it installed, and takes a person without programming experience through Spotify's setup.

## Positioning

Flow shows the signal path: what the source is, what the device receives, and every reason they differ. The page lets the visitor try exactly that.

## Capabilities and Constraints

- Local: FLAC, ALAC, WAV, AIFF, MP3, Ogg Vorbis; gapless; bit-perfect when nothing changes the samples.
- Spotify through Soloist: at most 160 kbps for now, Premium only, the person's own client ID and key, Soloist replaced every 90 days, sign-in every 180. Soloist has no build for Intel Macs.
- Equalizer: six bands and presets; local everywhere, Spotify on Linux only. Crossfade up to 12 seconds, local only.
- LDAC: Linux only, through PipeWire.
- About 100 MB of memory with the window open and 67 MB in the tray (PSS, one Linux laptop). No other performance numbers.
- The macOS app and the Windows installer are not signed.

## Brand Commitments

- Full title: "Flow: Audio Player for Spotify and Local Files".
- Not made or endorsed by Spotify; its name in text only.
- Follows Apple's Human Interface Guidelines, as the app does.
- Indonesian first, English under `/en/`.

## Evidence on Hand

The source code, the docs, and pictures taken from the real interface with an invented library. Not tried by anyone on the project: sound on Windows and macOS, a real LDAC headset. No users, quotes or awards to cite.

## Product Principles

1. Claim only what the code does.
2. The limit is said before the visitor meets it.
3. Every step of the setup names the button to press.

## Accessibility & Inclusion

WCAG 2.2 AA contrast, full keyboard use, complete without JavaScript, still with reduced motion, from 320 px to 2560 px, light and dark by the system.
