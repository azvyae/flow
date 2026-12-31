# Flow 0.4.0: contract

Soloist is the only Spotify player again: no player choice, no Spotify app mode. New: equalizer, crossfade, the website.

Measured on 2026-12-31 with Soloist 2.1.1.26: its own `audio.equalizer*` and `audio.crossfade*` settings do not work from outside (with either value of the `migrated_to_ps` flags). The equalizer keys only lower everything by 3 dB, and tracks do not overlap.

## A. Sound (internal/audio, internal/audio/eq, internal/audio/output)

- `core.Equalizer`, `core.EqualizerBands`, `core.Settings.CrossfadeSeconds` are the shared types.
- `internal/audio/eq`: pure Go. `Presets() []Preset{Name string; Gains [6]float64}` ("Flat" first, then the usual ones), `Filter` (biquads: low shelf, four peaks, high shelf) with coefficients that move smoothly, and `Preamp(gains) float64`, which lowers the level by the highest point of the combined curve so that nothing clips.
- `audio.Options.Equalizer`, `audio.Options.Crossfade`, `(*Player).SetEqualizer(core.Equalizer) error`, `(*Player).SetCrossfade(time.Duration) error`. Both work while music plays, without a gap or click; moving a band is heard within about 150 ms. `SetNext(path)` may crossfade; `SetNextSeamless(path)` never does (the next track of the same album).
- With both off, the path stays exactly as it is now: bit-perfect, integer, same buffer.
- Crossfade: equal power. Only between tracks with the same rate and channel count; otherwise the change is as today. Never longer than half of either track. Pause, seek, skip and position keep working during a crossfade. The new track counts as started when it begins to be heard.
- The reason `equalizer` is in `SignalPath.Reasons` while the equalizer changes samples.
- Linux only, for Spotify: `output.NewEqualizerSink() (*EqualizerSink, error)` puts a PipeWire filter-chain in Flow's own process, with `Set(core.Equalizer) error` (live), `Target(deviceID string) error` ("" follows the default), `Attach(pid int) error` (moves the streams of that process into the filter without restarting it, also streams that appear later), `Detach() error`, `Close() error`. Elsewhere it returns `output.ErrUnsupported`. It is not in Flow's device list and, if PipeWire allows, not in the desktop's list either.

## B. Website (site/)

flow.azvya.dev, Worker `flow-web`.

## C. Orchestrator

Everything else: internal/app, internal/spotify, internal/ui, the window, docs.
