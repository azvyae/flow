import { describe, expect, it } from 'vitest';
import {
  artworkSrc,
  badgeSpoken,
  describeDevice,
  describeFormat,
  describeOutput,
  formatBadge,
  formatBytes,
  formatResolution,
  formatShort,
  formatTime,
  formatTimeSpoken,
  formatTotal,
  joinArtists,
  playbackBadge,
  qualityOf,
  reasonStage,
  reasonText,
} from './format';
import type { AudioFormat, OutputDevice, SignalPath } from './api/types';

const fmt = (over: Partial<AudioFormat>): AudioFormat => ({
  codec: 'flac',
  lossless: true,
  sampleRate: 44100,
  bitDepth: 16,
  channels: 2,
  bitrateKbps: 0,
  tier: '',
  ...over,
});

const dac: OutputDevice = {
  id: 'usb',
  name: 'Aria DAC 2',
  kind: 'usb',
  isDefault: false,
  sampleRates: [44100, 48000, 96000, 192000, 384000],
  maxBitDepth: 32,
  bluetooth: null,
};

const path = (over: Partial<SignalPath>): SignalPath => ({
  source: fmt({ sampleRate: 96000, bitDepth: 24 }),
  output: { sampleRate: 96000, bitDepth: 24, channels: 2, exclusive: true },
  bitPerfect: true,
  reasons: [],
  device: dac,
  quality: 'hires',
  ...over,
});

describe('times', () => {
  it('formats clock times', () => {
    expect(formatTime(0)).toBe('0:00');
    expect(formatTime(7_400)).toBe('0:07');
    expect(formatTime(222_000)).toBe('3:42');
    expect(formatTime(3_729_000)).toBe('1:02:09');
    expect(formatTime(-171_000)).toBe('\u22122:51');
    expect(formatTime(-400)).toBe('0:00');
  });
  it('speaks times', () => {
    expect(formatTimeSpoken(222_000)).toBe('3 minutes 42 seconds');
    expect(formatTimeSpoken(60_000)).toBe('1 minute');
    expect(formatTimeSpoken(0)).toBe('0 seconds');
  });
  it('formats lengths of music', () => {
    expect(formatTotal(42_000)).toBe('42 sec');
    expect(formatTotal(43 * 60_000)).toBe('43 min');
    expect(formatTotal(72 * 60_000)).toBe('1 hr 12 min');
    expect(formatTotal(120 * 60_000)).toBe('2 hr');
  });
  it('formats sizes', () => {
    expect(formatBytes(310_000_000)).toBe('310 MB');
    expect(formatBytes(4_200_000_000)).toBe('4.2 GB');
  });
});

describe('audio formats', () => {
  it('writes resolutions', () => {
    expect(formatResolution(fmt({}))).toBe('16-bit/44.1 kHz');
    expect(formatResolution(fmt({ sampleRate: 96000, bitDepth: 24 }))).toBe('24-bit/96 kHz');
    expect(formatResolution(fmt({ sampleRate: 88200, bitDepth: 24 }))).toBe('24-bit/88.2 kHz');
    expect(formatResolution(fmt({ bitDepth: 0 }))).toBe('44.1 kHz');
    expect(formatResolution(null)).toBe('');
  });
  it('writes the compact table form', () => {
    expect(formatShort(fmt({}))).toBe('FLAC 16/44.1');
    expect(formatShort(fmt({ codec: 'alac', sampleRate: 96000, bitDepth: 24 }))).toBe('ALAC 24/96');
    expect(formatShort(fmt({ codec: 'mp3', lossless: false, bitDepth: 0, bitrateKbps: 320 }))).toBe('MP3 320');
    expect(formatShort(fmt({ codec: 'vorbis', lossless: false, bitDepth: 0 }))).toBe('Ogg Vorbis');
    expect(formatShort(null)).toBe('');
  });
  it('classifies quality', () => {
    expect(qualityOf(fmt({}))).toBe('lossless');
    expect(qualityOf(fmt({ sampleRate: 48000 }))).toBe('lossless');
    expect(qualityOf(fmt({ bitDepth: 24 }))).toBe('hires');
    expect(qualityOf(fmt({ sampleRate: 96000 }))).toBe('hires');
    expect(qualityOf(fmt({ codec: 'mp3', lossless: false }))).toBe('lossy');
    expect(qualityOf(null)).toBe('');
  });
  it('labels stored formats', () => {
    expect(formatBadge(fmt({}))).toEqual({ kind: 'lossless', label: 'Lossless', detail: '16-bit/44.1 kHz' });
    expect(formatBadge(fmt({ sampleRate: 192000, bitDepth: 24 }))).toEqual({
      kind: 'hires',
      label: 'Hi-Res Lossless',
      detail: '24-bit/192 kHz',
    });
    expect(formatBadge(fmt({ codec: 'mp3', lossless: false, bitDepth: 0, bitrateKbps: 320 }))).toEqual({
      kind: 'lossy',
      label: 'MP3',
      detail: '320 kbps',
    });
    expect(formatBadge(null)).toBeNull();
  });
  it('describes a format in one line', () => {
    expect(describeFormat(fmt({ sampleRate: 96000, bitDepth: 24, bitrateKbps: 2874 }))).toBe(
      'FLAC · 24-bit/96 kHz · Stereo · 2,874 kbps',
    );
    expect(describeFormat(fmt({ codec: 'spotify', lossless: false, bitDepth: 0, sampleRate: 0, tier: 'very_high' }))).toBe(
      'Spotify Very high · Stereo',
    );
    expect(describeFormat(null)).toBe('Unknown format');
  });
});

describe('playback badge', () => {
  it('says nothing when nothing plays', () => {
    expect(playbackBadge(path({ quality: '', source: null }))).toBeNull();
  });
  it('shows hi-res with rate and depth', () => {
    expect(playbackBadge(path({}))).toEqual({ kind: 'hires', label: 'Hi-Res Lossless', detail: '24-bit/96 kHz' });
  });
  it('shows lossless', () => {
    expect(playbackBadge(path({ quality: 'lossless', source: fmt({}) }))).toEqual({
      kind: 'lossless',
      label: 'Lossless',
      detail: '16-bit/44.1 kHz',
    });
  });
  it('shows the codec of a lossy source', () => {
    const source = fmt({ codec: 'vorbis', lossless: false, bitDepth: 0, bitrateKbps: 192 });
    expect(playbackBadge(path({ quality: 'lossy', source }))).toEqual({
      kind: 'lossy',
      label: 'Ogg Vorbis',
      detail: '192 kbps',
    });
  });
  it('shows a Spotify tier when the codec is not known', () => {
    const source = fmt({ codec: 'spotify', lossless: false, bitDepth: 0, sampleRate: 0, tier: 'high' });
    expect(playbackBadge(path({ quality: 'lossy', source }))).toEqual({ kind: 'lossy', label: 'Lossy', detail: 'High' });
  });
  it('shows the Bluetooth codec, whatever the file is', () => {
    const device: OutputDevice = {
      ...dac,
      kind: 'bluetooth',
      bluetooth: {
        codec: 'ldac',
        codecLabel: 'LDAC',
        available: [
          { id: 'sbc', label: 'SBC', bitrateKbps: 328 },
          { id: 'ldac', label: 'LDAC', bitrateKbps: 990 },
        ],
        canSwitch: true,
        ldacQuality: 'hq',
        canSetLdacQuality: true,
      },
    };
    expect(playbackBadge(path({ device, bitPerfect: false, reasons: ['bluetooth'] }))).toEqual({
      kind: 'bluetooth',
      label: 'LDAC',
      detail: '990 kbps',
    });
    const auto = { ...device, bluetooth: { ...device.bluetooth!, ldacQuality: 'auto' } };
    expect(playbackBadge(path({ device: auto }))?.detail).toBe('Adaptive');
    const sbc = { ...device, bluetooth: { ...device.bluetooth!, codec: 'sbc', codecLabel: 'SBC', ldacQuality: '' } };
    expect(playbackBadge(path({ device: sbc }))).toEqual({ kind: 'bluetooth', label: 'SBC', detail: '328 kbps' });
    const unknown = { ...device, bluetooth: { ...device.bluetooth!, codec: '', codecLabel: '', available: [] } };
    expect(playbackBadge(path({ device: unknown }))).toEqual({ kind: 'bluetooth', label: 'Bluetooth', detail: '' });
  });
  it('reads as one sentence', () => {
    expect(badgeSpoken({ kind: 'hires', label: 'Hi-Res Lossless', detail: '24-bit/96 kHz' }, true)).toBe(
      'Hi-Res Lossless, 24-bit/96 kHz, bit-perfect',
    );
    expect(badgeSpoken({ kind: 'bluetooth', label: 'LDAC', detail: '' }, false)).toBe(
      'Bluetooth, LDAC, not bit-perfect',
    );
  });
});

describe('signal path', () => {
  it('describes the output and the device', () => {
    expect(describeOutput(path({}))).toBe('24-bit/96 kHz · Stereo · Exclusive');
    expect(describeOutput(path({ output: { sampleRate: 48000, bitDepth: 24, channels: 2, exclusive: false } }))).toBe(
      '24-bit/48 kHz · Stereo · Shared',
    );
    expect(describeDevice(dac)).toBe('USB · up to 32-bit/384 kHz');
    expect(describeDevice({ ...dac, kind: 'unknown', sampleRates: [], maxBitDepth: 0 })).toBe('');
  });
  it('explains each reason in plain language', () => {
    const resampled = path({ output: { sampleRate: 48000, bitDepth: 24, channels: 2, exclusive: false } });
    expect(reasonText('resampled', resampled)).toBe('Converted from 96 kHz to 48 kHz, a rate this device accepts.');
    expect(reasonText('volume', path({}))).toMatch(/below 100%/);
    expect(reasonText('shared', path({}))).toMatch(/shared with other apps/);
    expect(reasonText('normalization', path({}))).toMatch(/normalization/);
    expect(reasonText('bluetooth', path({}))).toBe('Bluetooth compresses the audio again.');
    expect(reasonText('lossy_source', path({ source: fmt({ codec: 'mp3', lossless: false }) }))).toMatch(/^The source is MP3/);
    expect(reasonText('unknown', path({}))).toMatch(/does not report/);
    expect(reasonText('something-new', path({}))).toMatch(/does not report/);
  });
  it('places each reason on the path', () => {
    expect(reasonStage('lossy_source')).toBe('source');
    expect(reasonStage('resampled')).toBe('output');
    expect(reasonStage('volume')).toBe('output');
    expect(reasonStage('normalization')).toBe('output');
    expect(reasonStage('shared')).toBe('device');
    expect(reasonStage('bluetooth')).toBe('device');
    expect(reasonStage('unknown')).toBe('device');
  });
});

describe('artwork', () => {
  it('asks the local handler for the displayed size', () => {
    expect(artworkSrc('/artwork/abc', 40, 1)).toBe('/artwork/abc?s=48');
    expect(artworkSrc('/artwork/abc', 40, 2)).toBe('/artwork/abc?s=96');
    expect(artworkSrc('/artwork/abc', 176, 1.5)).toBe('/artwork/abc?s=384');
    expect(artworkSrc('/artwork/abc', 4000, 2)).toBe('/artwork/abc?s=1024');
    expect(artworkSrc('/artwork/abc?v=2', 64, 1)).toBe('/artwork/abc?v=2&s=64');
  });
  it('leaves every other URL alone', () => {
    expect(artworkSrc('https://i.scdn.co/image/xyz', 64, 2)).toBe('https://i.scdn.co/image/xyz');
    expect(artworkSrc('data:image/svg+xml,abc', 64, 2)).toBe('data:image/svg+xml,abc');
    expect(artworkSrc('', 64, 2)).toBe('');
  });
});

describe('names', () => {
  it('joins artists', () => {
    expect(joinArtists([])).toBe('');
    expect(joinArtists([{ name: 'A' }])).toBe('A');
    expect(joinArtists([{ name: 'A' }, { name: 'B' }])).toBe('A & B');
    expect(joinArtists([{ name: 'A' }, { name: 'B' }, { name: 'C' }])).toBe('A, B & C');
  });
});
