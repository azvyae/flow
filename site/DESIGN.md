---
name: Flow
description: The app's own window on a night-blue field, with the line of its icon running through
colors:
    night: "#232a55"
    peach: "#fbbd96"
    bg: "#ffffff"
    side: "#f2f2f0"
    text: "#1f1f1f"
    quiet: "#5c5c5c"
    accent: "#006ae0"
    good: "#0f766e"
    warn: "#7d5000"
    bg-dark: "#1e1e1e"
    side-dark: "#262626"
    raised-dark: "#2c2c2e"
    accent-dark: "#0a6cdf"
typography:
    display:
        fontFamily: "Wix Madefor Display, system-ui, sans-serif"
        fontSize: "clamp(2.35rem, 5.4vw, 4.5rem)"
        fontWeight: 720
        lineHeight: 1.04
        letterSpacing: "-0.032em"
    headline:
        fontFamily: "Wix Madefor Display, system-ui, sans-serif"
        fontSize: "clamp(1.75rem, 3.3vw, 2.625rem)"
        fontWeight: 700
        lineHeight: 1.12
    body:
        fontFamily: "system-ui, sans-serif"
        fontSize: "1.0625rem"
        lineHeight: 1.55
rounded:
    control: "10px"
    window: "12px"
    panel: "14px"
    stage: "16px"
---

# Design System: Flow

## Overview

**Creative North Star: "One line through"**

The icon is a sound wave on a night-blue tile. On the site that line runs behind the app's window, and through the app in the signal path: what comes out has the same shape as what went in, unless something changed it. Everything else is quiet and belongs to the app: its greys, its blue, its controls.

The brief pins the direction (the app's look, Apple's HIG), so no concept was rolled.

## Colors

- **Night** and **peach** are the two colours of the icon. Night fills whole fields: the hero, the part about Spotify's limit, the close, the stage of the signal path. Peach is the line, and the main action on night.
- **Greys, accent, good and warn** are the app's palette (`internal/ui/theme.go`), light and dark, following the system. Blue is for controls and links on grey. Good and warn only ever carry a verdict on sound.

No green, and nothing that recalls Spotify.

## Typography

Headings in Wix Madefor Display (one variable file, Latin): round ends like the icon's line. Text in the visitor's system font, the rule the app follows too. Mono only for what is typed, copied or found on disk.

## Layout

A container of 73.75rem, as wide as the picture of the window. Two columns with the heading left. Sections are separated by space and by fields of night, lists by 1px rules. No cards. 60rem: one column. 44rem: the table becomes a list, the hero shows the part of the window with the verdict.

## Components

- **Window:** a real picture of the app, 12px corners, a hairline and one soft shadow below. It stands across the end of the night field.
- **Signal path (signature):** the stage with the line before and after Flow, the controls, and the panel as in the app. After the app the line is peach when unchanged and pale blue when changed; it gets lower with the volume, stepped with another sample rate, plainer with a lossy source.
- **Segmented control, switch, slider:** as on Apple's systems, 44px high.
- **Steps:** numbers on one thin line, as the parts of the signal path in the app.

## Motion

Springs from the `smooth-animation` skill, interruptible. The hero's line settles once on arrival. In the signal path the line answers each change and follows the slider directly; the thumb of a segmented control travels on `ios.segment`. A press answers at once and fades slowly. Nothing appears on scroll. Reduced motion: everything is in place at once.

## Do's and Don'ts

- **Do** use real pictures of the app, never a drawing of its window.
- **Do** say the limit in the first view.
- **Don't** use Spotify's logo, colour or layout.
- **Don't** put a small label above a heading, colour text with a gradient, or line up equal cards.
