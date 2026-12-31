// Package audio is Flow's local playback engine: it decodes audio files in
// pure Go and plays them through the system's audio service without
// touching the samples, unless the equalizer or the crossfade is on.
//
// The pieces:
//
//   - Probe and OpenDecoder read FLAC, ALAC, WAV, AIFF, MP3 and Ogg Vorbis.
//   - Player plays a file, preloads the next one and switches to it without
//     a gap when the formats match.
//   - The equalizer (package eq) and the crossfade work on floats, in their
//     own stream; process.go says how that one replaces the untouched one.
//   - Devices and WatchDevices list the output devices of the system.
//
// output.EqualizerSink is the same equalizer for the sound of another program.
//
// Underneath, package output talks to PipeWire, WASAPI or Core Audio, and
// package ring carries the samples from the decoder to the device callback.
package audio
