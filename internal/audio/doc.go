// Package audio is Swara's local playback engine: it decodes audio files in
// pure Go and plays them through the system's audio service without
// touching the samples.
//
// The pieces:
//
//   - Probe and OpenDecoder read FLAC, ALAC, WAV, AIFF, MP3 and Ogg Vorbis.
//   - Player plays a file, preloads the next one and switches to it without
//     a gap when the formats match.
//   - Devices and WatchDevices list the output devices of the system.
//
// Underneath, package output talks to PipeWire, WASAPI or Core Audio, and
// package ring carries the samples from the decoder to the device callback.
package audio
