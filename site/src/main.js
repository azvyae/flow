import { ios } from "./motion/ios.js";
import { presets } from "./motion/smooth.js";
import { createSpringValue } from "./motion/web.js";
import { signal } from "./signal.js";
import { heroLine, STILL, signalLines } from "./wave.js";

for (const button of document.querySelectorAll("[data-copy]")) {
    const label = button.textContent;
    let timer;
    button.addEventListener("click", async () => {
        await navigator.clipboard.writeText(button.dataset.copy);
        button.textContent = button.dataset.done;
        clearTimeout(timer);
        timer = setTimeout(() => {
            button.textContent = label;
        }, 1600);
    });
}

// The download button names the visitor's system and leads to its part of the page.
const { userAgent } = navigator;
const system =
    /Android|iPhone|iPad|CrOS/.test(userAgent) ||
    (/Macintosh/.test(userAgent) && navigator.maxTouchPoints > 1)
        ? undefined
        : [
              ["windows", "Windows", /Windows NT/],
              ["macos", "macOS", /Macintosh/],
              ["linux", "Linux", /Linux/],
          ].find(([, , pattern]) => pattern.test(userAgent));
if (system)
    for (const button of document.querySelectorAll("[data-get]")) {
        button.href += `#${system[0]}`;
        button.querySelector("span").textContent = `${button.dataset.get} ${system[1]}`;
    }

const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

// The hero's line comes in and settles behind the window.
const line = document.querySelector(".line path");
if (line && !calm) {
    const phase = createSpringValue(-9, (p) => line.setAttribute("d", heroLine(2560, 200, p)), {
        epsilon: 0.004,
    });
    phase.to(0, { spring: { response: 2.6, dampingRatio: 1 } });
}

const controls = document.querySelector(".controls");
if (controls) {
    const part = controls.closest(".signal");
    const [before, after] = part.querySelectorAll(".stage > svg path");
    const drawn = { ...STILL };
    const draw = () => {
        const [a, b] = signalLines(600, 200, drawn);
        before.setAttribute("d", a);
        after.setAttribute("d", b);
    };
    const moving = Object.fromEntries(
        Object.keys(STILL).map((name) => [
            name,
            createSpringValue(
                STILL[name],
                (x) => {
                    drawn[name] = x;
                    draw();
                },
                { spring: presets.smooth, epsilon: 0.002 },
            ),
        ]),
    );
    const words = part.querySelectorAll("[data-when]");
    const { volume } = controls.elements;
    const percent = controls.querySelector("output");
    const update = () => {
        const { source, device, exclusive, equalizer } = controls.elements;
        const choice = {
            source: source.value,
            device: device.value,
            exclusive: exclusive.checked,
            equalizer: equalizer.checked,
            volume: volume.valueAsNumber,
        };
        const now = signal(choice);
        for (const word of words) word.hidden = !now.words.has(word.dataset.when);
        after.classList.toggle("changed", !now.perfect);
        percent.textContent = `${choice.volume}%`;
        volume.style.setProperty("--at", `${((choice.volume - 20) / 80) * 100}%`);
        moving.detail.to(choice.source === "flac" ? 1 : 0);
        moving.bass.to(choice.equalizer ? 1 : 0);
        moving.steps.to(now.resampled ? 1 : 0);
        // The line follows the finger on the slider, without a spring of its own.
        if (moving.volume.target !== choice.volume / 100) moving.volume.set(choice.volume / 100);
    };
    controls.addEventListener("input", update);
    controls.addEventListener("submit", (event) => event.preventDefault());

    // One thumb per group of choices, which travels to the one chosen.
    for (const group of controls.querySelectorAll(".segments > div")) {
        const thumb = document.createElement("i");
        group.prepend(thumb);
        const place = () => {
            const { offsetLeft, offsetTop, offsetWidth, offsetHeight } =
                group.querySelector("label:has(:checked)");
            return [offsetLeft, offsetTop, offsetWidth, offsetHeight];
        };
        const box = place();
        const put = () => {
            thumb.style.transform = `translate(${box[0]}px, ${box[1]}px)`;
            thumb.style.width = `${box[2]}px`;
            thumb.style.height = `${box[3]}px`;
        };
        const springs = box.map((from, i) =>
            createSpringValue(
                from,
                (x) => {
                    box[i] = x;
                    put();
                },
                { spring: ios.segment },
            ),
        );
        group.classList.add("live");
        group.addEventListener("change", () => {
            const to = place();
            springs.forEach((s, i) => {
                s.to(to[i]);
            });
        });
        new ResizeObserver(() => {
            const to = place();
            springs.forEach((s, i) => {
                s.set(to[i]);
            });
        }).observe(group);
    }
    update(); // the browser may have kept a choice from before a reload
}

// The list of steps marks the one being read.
const guide = document.querySelector(".guide");
if (guide) {
    const links = new Map([...document.querySelectorAll(".steps a")].map((a) => [a.hash.slice(1), a]));
    const seen = new Set();
    const watch = new IntersectionObserver(
        (entries) => {
            for (const { target, isIntersecting } of entries)
                seen[isIntersecting ? "add" : "delete"](target.id);
            const [first] = [...links.keys()].filter((id) => seen.has(id));
            for (const [id, a] of links)
                if (id === first) a.setAttribute("aria-current", "step");
                else a.removeAttribute("aria-current");
        },
        { rootMargin: "-20% 0px -45% 0px" },
    );
    for (const step of guide.children) watch.observe(step);
}
