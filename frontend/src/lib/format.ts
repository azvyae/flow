// Every label the interface derives from data: times, counts, audio formats, the quality
// badge and the plain-language reasons in the signal path. Pure functions, tested in format.test.ts.
import type { AudioFormat, OutputDevice, SignalPath } from './api/types';

// The interface is in English, so numbers are grouped the English way on every system.
const numberFormat = new Intl.NumberFormat('en-US');

/** 20000 -> "20,000". */
export function formatNumber(n: number): string {
  return numberFormat.format(n);
}

/** "1 song", "12 songs". */
export function formatCount(n: number, singular: string, plural = singular + 's'): string {
  return `${formatNumber(n)} ${n === 1 ? singular : plural}`;
}

/** A clock time: "0:07", "3:42", "1:02:09". Negative values get a minus sign ("-2:51"). */
export function formatTime(ms: number): string {
  const negative = ms < 0;
  const total = Math.floor(Math.abs(ms) / 1000);
  const s = total % 60;
  const m = Math.floor(total / 60) % 60;
  const h = Math.floor(total / 3600);
  const body =
    h > 0 ? `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}` : `${m}:${String(s).padStart(2, '0')}`;
  // U+2212, the real minus sign: it has the width of a digit in tabular figures.
  return negative && total > 0 ? `\u2212${body}` : body;
}

/** A spoken time for assistive technology: "3 minutes 42 seconds". */
export function formatTimeSpoken(ms: number): string {
  const total = Math.floor(Math.max(0, ms) / 1000);
  const s = total % 60;
  const m = Math.floor(total / 60) % 60;
  const h = Math.floor(total / 3600);
  const parts: string[] = [];
  if (h) parts.push(formatCount(h, 'hour'));
  if (m) parts.push(formatCount(m, 'minute'));
  if (s || parts.length === 0) parts.push(formatCount(s, 'second'));
  return parts.join(' ');
}

/** A length of music: "42 sec", "43 min", "1 hr 12 min". */
export function formatTotal(ms: number): string {
  const totalMinutes = Math.round(ms / 60000);
  if (ms < 60000) return `${Math.round(ms / 1000)} sec`;
  if (totalMinutes < 60) return `${totalMinutes} min`;
  const h = Math.floor(totalMinutes / 60);
  const m = totalMinutes % 60;
  return m ? `${formatNumber(h)} hr ${m} min` : `${formatNumber(h)} hr`;
}

/** "128 GB", "4.2 GB", "310 MB". */
export function formatBytes(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit++;
  }
  return `${value >= 100 || unit === 0 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
}

const codecNames: Record<string, string> = {
  flac: 'FLAC',
  alac: 'ALAC',
  wav: 'WAV',
  aiff: 'AIFF',
  mp3: 'MP3',
  vorbis: 'Ogg Vorbis',
  opus: 'Opus',
  aac: 'AAC',
  spotify: 'Spotify',
};

/** "flac" -> "FLAC". Unknown codecs are shown in capitals rather than hidden. */
export function codecName(codec: string): string {
  return codecNames[codec] ?? codec.toUpperCase();
}

/** 44100 -> "44.1 kHz", 96000 -> "96 kHz". */
export function formatRate(hz: number): string {
  if (hz <= 0) return '';
  const khz = hz / 1000;
  return `${Number.isInteger(khz) ? khz : khz.toFixed(1)} kHz`;
}

/** "24-bit/96 kHz"; only the part that is known. */
export function formatResolution(format: { sampleRate: number; bitDepth: number } | null): string {
  if (!format) return '';
  const rate = formatRate(format.sampleRate);
  const depth = format.bitDepth > 0 ? `${format.bitDepth}-bit` : '';
  return depth && rate ? `${depth}/${rate}` : depth || rate;
}

/** The compact form for table cells: "FLAC 24/96", "FLAC 16/44.1", "MP3 320". */
export function formatShort(format: AudioFormat | null): string {
  if (!format) return '';
  const name = codecName(format.codec);
  if (format.lossless && format.bitDepth > 0 && format.sampleRate > 0) {
    const khz = format.sampleRate / 1000;
    return `${name} ${format.bitDepth}/${Number.isInteger(khz) ? khz : khz.toFixed(1)}`;
  }
  return format.bitrateKbps > 0 ? `${name} ${format.bitrateKbps}` : name;
}

/** "Stereo", "Mono", "5.1"-style counts stay numeric: "6 channels". */
export function formatChannels(channels: number): string {
  if (channels === 1) return 'Mono';
  if (channels === 2) return 'Stereo';
  return channels > 0 ? `${channels} channels` : '';
}

/** Lossless above CD and DAT resolution (more than 16 bits or more than 48 kHz). */
export function isHiRes(format: AudioFormat | null): boolean {
  return Boolean(format?.lossless && (format.bitDepth > 16 || format.sampleRate > 48000));
}

/** The one-word quality of a stored format, as the Go side computes it for the playing track. */
export function qualityOf(format: AudioFormat | null): 'hires' | 'lossless' | 'lossy' | '' {
  if (!format) return '';
  if (!format.lossless) return 'lossy';
  return isHiRes(format) ? 'hires' : 'lossless';
}

const tierNames: Record<string, string> = {
  low: 'Low',
  normal: 'Normal',
  high: 'High',
  very_high: 'Very high',
  lossless: 'Lossless',
};

export type BadgeKind = 'hires' | 'lossless' | 'lossy' | 'bluetooth';

export interface QualityBadge {
  kind: BadgeKind;
  /** "Lossless", "Hi-Res Lossless", "MP3", "LDAC" */
  label: string;
  /** "24-bit/96 kHz", "320 kbps", "990 kbps"; "" when there is nothing honest to add */
  detail: string;
}

/** The badge for a stored format (album pages, tables). Null when the format is unknown. */
export function formatBadge(format: AudioFormat | null): QualityBadge | null {
  const quality = qualityOf(format);
  if (!format || !quality) return null;
  if (quality === 'hires') return { kind: 'hires', label: 'Hi-Res Lossless', detail: formatResolution(format) };
  if (quality === 'lossless') return { kind: 'lossless', label: 'Lossless', detail: formatResolution(format) };
  const known = format.codec !== '' && format.codec !== 'spotify';
  return {
    kind: 'lossy',
    label: known ? codecName(format.codec) : 'Lossy',
    detail: format.bitrateKbps > 0 ? `${format.bitrateKbps} kbps` : (tierNames[format.tier] ?? ''),
  };
}

const ldacKbps: Record<string, number> = { hq: 990, sq: 660, mq: 330 };

/**
 * The badge in the playback bar. Over Bluetooth the codec of the link is the honest
 * headline, whatever the file is; otherwise it is the quality of what plays.
 * Null when nothing plays.
 */
export function playbackBadge(path: SignalPath): QualityBadge | null {
  if (!path.quality) return null;
  const bt = path.device.kind === 'bluetooth' ? path.device.bluetooth : null;
  if (path.device.kind === 'bluetooth') {
    const kbps =
      bt?.codec === 'ldac' && ldacKbps[bt.ldacQuality]
        ? ldacKbps[bt.ldacQuality]
        : (bt?.available.find((c) => c.id === bt.codec)?.bitrateKbps ?? 0);
    return {
      kind: 'bluetooth',
      label: bt?.codecLabel || 'Bluetooth',
      detail: bt?.codec === 'ldac' && bt.ldacQuality === 'auto' ? 'Adaptive' : kbps > 0 ? `${kbps} kbps` : '',
    };
  }
  if (path.quality === 'hires' || path.quality === 'lossless') {
    return {
      kind: path.quality,
      label: path.quality === 'hires' ? 'Hi-Res Lossless' : 'Lossless',
      detail: formatResolution(path.source),
    };
  }
  return formatBadge(path.source) ?? { kind: 'lossy', label: 'Lossy', detail: '' };
}

/** The badge as one sentence for assistive technology. */
export function badgeSpoken(badge: QualityBadge, bitPerfect: boolean): string {
  const quality = badge.kind === 'bluetooth' ? `Bluetooth, ${badge.label}` : badge.label;
  return [quality, badge.detail, bitPerfect ? 'bit-perfect' : 'not bit-perfect'].filter(Boolean).join(', ');
}

/** One line per format: "FLAC · 24-bit/96 kHz · Stereo · 2,874 kbps". */
export function describeFormat(format: AudioFormat | null): string {
  if (!format) return 'Unknown format';
  const parts = [
    format.codec === 'spotify' ? (tierNames[format.tier] ? `Spotify ${tierNames[format.tier]}` : 'Spotify') : codecName(format.codec),
    formatResolution(format),
    formatChannels(format.channels),
    format.bitrateKbps > 0 ? `${formatNumber(format.bitrateKbps)} kbps` : '',
  ];
  return parts.filter(Boolean).join(' · ');
}

/** "24-bit/96 kHz · Stereo · Exclusive". */
export function describeOutput(path: SignalPath): string {
  const o = path.output;
  if (o.sampleRate <= 0 && o.bitDepth <= 0) return 'Unknown format';
  return [formatResolution(o), formatChannels(o.channels), o.exclusive ? 'Exclusive' : 'Shared'].filter(Boolean).join(' · ');
}

const kindNames: Record<string, string> = {
  builtin: 'Built-in',
  headphones: 'Headphones',
  usb: 'USB',
  hdmi: 'HDMI',
  bluetooth: 'Bluetooth',
  network: 'Network',
  virtual: 'Virtual',
};

export function deviceKindLabel(kind: string): string {
  return kindNames[kind] ?? '';
}

/** "USB · up to 32-bit/384 kHz". */
export function describeDevice(device: OutputDevice): string {
  const top = device.sampleRates.length ? Math.max(...device.sampleRates) : 0;
  const limit =
    top > 0 || device.maxBitDepth > 0
      ? `up to ${formatResolution({ sampleRate: top, bitDepth: device.maxBitDepth })}`
      : '';
  return [deviceKindLabel(device.kind), limit].filter(Boolean).join(' · ');
}

const ldacNames: Record<string, string> = {
  auto: 'Automatic',
  hq: 'Best sound (990 kbps)',
  sq: 'Balanced (660 kbps)',
  mq: 'Best connection (330 kbps)',
};

export function ldacQualityLabel(quality: string): string {
  return ldacNames[quality] ?? quality;
}

export const ldacQualities = ['auto', 'hq', 'sq', 'mq'] as const;

/** Why the path is not bit-perfect, one plain sentence per reason. */
export function reasonText(reason: string, path: SignalPath): string {
  const source = path.source;
  switch (reason) {
    case 'resampled': {
      const from = formatRate(source?.sampleRate ?? 0);
      const to = formatRate(path.output.sampleRate);
      return from && to && from !== to
        ? `Converted from ${from} to ${to}, a rate this device accepts.`
        : 'The sample rate is converted to one this device accepts.';
    }
    case 'volume':
      return 'The volume in Swara is below 100%, so the samples are scaled.';
    case 'shared':
      return 'The device is shared with other apps, so the system mixer may change the audio.';
    case 'normalization':
      return 'Loudness normalization changes the level of the audio.';
    case 'bluetooth': {
      const codec = path.device.bluetooth?.codecLabel;
      return codec
        ? `Bluetooth compresses the audio again with ${codec}.`
        : 'Bluetooth compresses the audio again.';
    }
    case 'lossy_source':
      return source && source.codec && source.codec !== 'spotify'
        ? `The source is ${codecName(source.codec)}, a lossy format: detail was removed when it was made.`
        : 'The source is a lossy stream: detail was removed before it reached Swara.';
    default:
      return 'The system does not report how it handles the audio.';
  }
}

/** Which link of the path a reason belongs to: before the output stage, or between it and the device. */
export function reasonStage(reason: string): 'source' | 'output' | 'device' {
  if (reason === 'lossy_source') return 'source';
  if (reason === 'resampled' || reason === 'volume' || reason === 'normalization') return 'output';
  return 'device';
}

// Sizes the artwork handler is asked for. A short ladder keeps its disk cache small
// and lets neighbouring views share files.
const artworkSizes = [48, 64, 96, 128, 192, 256, 384, 512, 768, 1024];

/**
 * The URL to load for artwork shown at `cssPx` wide. Local artwork ("/artwork/<key>")
 * is asked for at the displayed size times the device pixel ratio, rounded up to the
 * ladder; every other URL (Spotify images, data URLs) is used exactly as given.
 */
export function artworkSrc(url: string, cssPx: number, dpr = 1): string {
  if (!url || !url.startsWith('/artwork/')) return url;
  const wanted = Math.ceil(cssPx * Math.max(1, dpr));
  const size = artworkSizes.find((s) => s >= wanted) ?? artworkSizes[artworkSizes.length - 1];
  return `${url}${url.includes('?') ? '&' : '?'}s=${size}`;
}

/** "A", "A & B", "A, B & C". */
export function joinArtists(artists: { name: string }[]): string {
  const names = artists.map((a) => a.name);
  if (names.length <= 1) return names[0] ?? '';
  return `${names.slice(0, -1).join(', ')} & ${names[names.length - 1]}`;
}
