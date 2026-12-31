// What Flow's signal path says about a choice of source, device and settings.
// The rules follow internal/audio/player.go and internal/ui/signal.go; only the example devices are invented.

/** Highest sample rate of each example device, in kHz. */
const RATES = { dac: 192, speakers: 48, bluetooth: 96 };
const SOURCES = { flac: 96, mp3: 44.1, spotify: 44.1 };

export const START = { source: "flac", device: "dac", exclusive: true, volume: 100, equalizer: false };

/**
 * The words to show, by the names in the page's `data-when`.
 * @param {{source: string, device: string, exclusive: boolean, volume: number, equalizer: boolean}} choice
 */
export function signal({ source, device, exclusive, volume, equalizer }) {
    const spotify = source === "spotify";
    // 44.1 kHz is a rate the example DAC and headset take; the speakers only know 48.
    const resampled = SOURCES[source] > RATES[device] || (device === "speakers" && SOURCES[source] !== 48);
    const reasons = [
        source === "mp3" && "lossy",
        spotify && "limit",
        resampled && (source === "flac" ? "resampled-flac" : "resampled"),
        volume < 100 && "volume",
        equalizer && (spotify ? "equalizer-spotify" : "equalizer"),
        !exclusive && "shared",
        device === "bluetooth" && "bluetooth",
    ].filter(Boolean);
    const rate = resampled ? RATES[device] : SOURCES[source];
    return {
        reasons,
        resampled,
        perfect: reasons.length === 0,
        words: new Set([
            `source-${source}`,
            `device-${device}`,
            `out-${rate}${source === "flac" ? "-24" : ""}`,
            exclusive ? "mode-exclusive" : "mode-shared",
            `verdict-${Math.min(2, reasons.length)}`,
            reasons.length ? "changed" : "perfect",
            ...reasons,
        ]),
    };
}
