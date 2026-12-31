// The mock's library: 20,000 tracks made from a fixed seed, so every run and every
// screenshot shows the same data. All names are invented by combining word lists; no
// real artist, album or cover is used. Artwork is drawn as small SVG data URLs.
import type { Album, Artist, AudioFormat, Track } from './types';

export const TRACK_TOTAL = 20_000;

/** Deterministic random numbers (mulberry32). */
function createRandom(seed: number) {
  let a = seed >>> 0;
  const next = () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return {
    next,
    int: (min: number, max: number) => min + Math.floor(next() * (max - min + 1)),
    pick: <T>(list: readonly T[]): T => list[Math.floor(next() * list.length)],
    chance: (p: number) => next() < p,
  };
}

const given = ['Ilse', 'Mira', 'Tobin', 'Anouk', 'Corin', 'Odile', 'Jarek', 'Senna', 'Thea', 'Lorcan', 'Wren', 'Idris', 'Maren', 'Kasimir', 'Noor', 'Elio', 'Saskia', 'Bram', 'Yara', 'Tamsin', 'Ravi', 'Linnea', 'Oskar', 'Nadia', 'Emre', 'Freya', 'Hollis', 'Ines', 'Jonah', 'Kaya'];
const family = ['Valdane', 'Okonwe', 'Harrowgate', 'Estrelle', 'Maravel', 'Tennick', 'Sorrelby', 'Kestrane', 'Ashgrove', 'Dellacourt', 'Quillon', 'Wexcombe', 'Arvenhall', 'Solberga', 'Nakamori', 'Brightwater', 'Lowmoor', 'Castellane', 'Whitlow', 'Rowanoak', 'Belmonde', 'Kaldera', 'Innesfree', 'Thornquist', 'Abernant', 'Vermeiren', 'Halvorsdal', 'Ostrander', 'Pellamy', 'Zadravec'];
const adjectives = ['Paper', 'Quiet', 'Silver', 'Hollow', 'Amber', 'Distant', 'Velvet', 'Northern', 'Slow', 'Electric', 'Pale', 'Hidden', 'Golden', 'Lunar', 'Winter', 'Salt', 'Copper', 'Glass', 'Late', 'Open', 'Blue', 'Tender', 'Borrowed', 'Faint', 'Second'];
const plurals = ['Lanterns', 'Harbours', 'Orchards', 'Signals', 'Motels', 'Rivers', 'Satellites', 'Gardens', 'Windows', 'Tides', 'Meridians', 'Foxes', 'Cartographers', 'Lighthouses', 'Arcades', 'Sparrows', 'Engines', 'Parades', 'Summers', 'Diagrams', 'Rooms', 'Letters', 'Machines', 'Islands', 'Hours'];
const nouns = ['Atlas', 'Tram', 'Harbour', 'Meridian', 'Lantern', 'Orchard', 'Signal', 'Static', 'Monsoon', 'Parade', 'Cinder', 'Ember', 'Fathom', 'Tundra', 'Quartz', 'Saffron', 'Juniper', 'Harvest', 'Mirage', 'Compass', 'Weather', 'Archive', 'Motorway', 'Daylight', 'Undertow', 'Postcard', 'Telegraph', 'Lowlands', 'Aviary', 'Ferry'];
const places = ['Halden', 'Northlight', 'Marrow Street', 'Kestrel Bay', 'Ostwick', 'Vantry', 'Sable Point', 'Elmhaven', 'Corran', 'Tessaly'];
const ensembles = ['Quartet', 'Trio', 'Ensemble', 'Collective', 'Orchestra', 'Sextet'];
const gerunds = ['Leaving', 'Counting', 'Waiting for', 'Chasing', 'Borrowing', 'Folding', 'Learning', 'Mapping', 'Keeping', 'Losing', 'Naming', 'Drawing'];
const numbers = ['Two', 'Three', 'Five', 'Seven', 'Nine', 'Eleven', 'Twelve', 'Forty'];
const times = ['Dawn', 'Noon', 'Dusk', 'Midnight', '4 a.m.', 'First Light'];
const genres = ['Jazz', 'Folk', 'Electronic', 'Classical', 'Ambient', 'Indie Rock', 'Soul', 'Chamber Pop', 'Post-Rock', 'Singer-Songwriter', 'Downtempo', 'Soundtrack'];

type Random = ReturnType<typeof createRandom>;

function artistName(r: Random): string {
  const roll = r.next();
  if (roll < 0.46) return `${r.pick(given)} ${r.pick(family)}`;
  if (roll < 0.7) return `The ${r.pick(adjectives)} ${r.pick(plurals)}`;
  if (roll < 0.86) return `${r.pick(adjectives)} ${r.pick(nouns)}`;
  if (roll < 0.94) return `${r.pick(places)} ${r.pick(ensembles)}`;
  return `${r.pick(given)} ${r.pick(family)} ${r.pick(ensembles)}`;
}

function albumTitle(r: Random): string {
  const roll = r.next();
  if (roll < 0.26) return `${r.pick(adjectives)} ${r.pick(nouns)}`;
  if (roll < 0.42) return `${r.pick(nouns)} of ${r.pick(plurals)}`;
  if (roll < 0.54) return `Songs for the ${r.pick(adjectives)} ${r.pick(nouns)}`;
  if (roll < 0.66) return `${r.pick(numbers)} ${r.pick(plurals)}`;
  if (roll < 0.76) return `After the ${r.pick(nouns)}`;
  if (roll < 0.86) return `${r.pick(gerunds)} ${r.pick(plurals)}`;
  if (roll < 0.93) return `Live at ${r.pick(places)}`;
  return `${r.pick(nouns)}, ${r.pick(nouns)}`;
}

function trackTitle(r: Random): string {
  const roll = r.next();
  if (roll < 0.3) return `${r.pick(adjectives)} ${r.pick(nouns)}`;
  if (roll < 0.46) return `${r.pick(gerunds)} ${r.pick(plurals)}`;
  if (roll < 0.58) return `${r.pick(nouns)}`;
  if (roll < 0.68) return `${r.pick(places)} at ${r.pick(times)}`;
  if (roll < 0.78) return `Letter to ${r.pick(given)}`;
  if (roll < 0.86) return `No ${r.pick(plurals)}`;
  if (roll < 0.93) return `${r.pick(nouns)} No. ${r.int(1, 9)}`;
  return `${r.pick(nouns)} (Interlude)`;
}

const lossless = (codec: string, sampleRate: number, bitDepth: number): AudioFormat => ({
  codec,
  lossless: true,
  sampleRate,
  bitDepth,
  channels: 2,
  // FLAC and ALAC land near 60% of the PCM rate; WAV and AIFF are the PCM rate.
  bitrateKbps: Math.round(((sampleRate * bitDepth * 2) / 1000) * (codec === 'wav' || codec === 'aiff' ? 1 : 0.6)),
  tier: '',
});
const lossy = (codec: string, bitrateKbps: number): AudioFormat => ({
  codec,
  lossless: false,
  sampleRate: 44100,
  bitDepth: 0,
  channels: 2,
  bitrateKbps,
  tier: '',
});

// Cumulative shares of a plausible collection: mostly CD-quality FLAC, some hi-res, a little lossy.
const formatTable: [number, AudioFormat][] = [
  [0.5, lossless('flac', 44100, 16)],
  [0.68, lossless('flac', 96000, 24)],
  [0.74, lossless('flac', 48000, 24)],
  [0.78, lossless('flac', 192000, 24)],
  [0.81, lossless('flac', 88200, 24)],
  [0.87, lossless('alac', 44100, 16)],
  [0.89, lossless('wav', 44100, 16)],
  [0.9, lossless('aiff', 48000, 24)],
  [0.96, lossy('mp3', 320)],
  [0.98, lossy('mp3', 256)],
  [1, lossy('vorbis', 192)],
];

/** HSL (degrees, 0..100, 0..100) as a hex colour, so the SVG needs no percent signs. */
function hsl(h: number, s: number, l: number): string {
  const a = (s / 100) * Math.min(l / 100, 1 - l / 100);
  const channel = (n: number) => {
    const k = (n + h / 30) % 12;
    const value = l / 100 - a * Math.max(-1, Math.min(k - 3, 9 - k, 1));
    return Math.round(value * 255).toString(16).padStart(2, '0');
  };
  return `#${channel(0)}${channel(8)}${channel(4)}`;
}

/** A cover in the manner of a printed sleeve: flat colour and one simple figure. */
export function artworkFor(seed: number): string {
  const r = createRandom(seed * 7919 + 17);
  const hue = r.int(0, 359);
  const dark = r.chance(0.45);
  const bg = hsl(hue, r.int(18, 42), dark ? r.int(16, 26) : r.int(80, 90));
  const ink = hsl((hue + r.pick([150, 180, 200, 30])) % 360, r.int(40, 70), dark ? r.int(62, 76) : r.int(34, 48));
  const soft = hsl(hue, r.int(20, 40), dark ? r.int(30, 40) : r.int(66, 76));
  let figure = '';
  switch (r.int(0, 5)) {
    case 0: {
      const n = r.int(3, 5);
      for (let i = 0; i < n; i++) figure += `<circle cx='100' cy='100' r='${78 - i * (60 / n)}' fill='${i % 2 ? bg : i === 0 ? soft : ink}'/>`;
      break;
    }
    case 1: {
      const n = r.int(4, 7);
      const h = 120 / n;
      for (let i = 0; i < n; i++) figure += `<rect x='${40 + i * 6}' y='${40 + i * h}' width='${120 - i * 12}' height='${(h * 0.62).toFixed(1)}' fill='${i % 3 === 0 ? ink : soft}'/>`;
      break;
    }
    case 2: {
      const cx = r.int(70, 130);
      figure = `<rect x='0' y='${r.int(96, 128)}' width='200' height='104' fill='${soft}'/><circle cx='${cx}' cy='${r.int(70, 96)}' r='${r.int(30, 46)}' fill='${ink}'/>`;
      break;
    }
    case 3: {
      const n = r.int(4, 6);
      const step = 120 / (n - 1);
      for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) figure += `<circle cx='${(40 + x * step).toFixed(1)}' cy='${(40 + y * step).toFixed(1)}' r='${((x + y) % 3 === 0 ? 9 : 5)}' fill='${(x * y) % 4 === 1 ? ink : soft}'/>`;
      break;
    }
    case 4: {
      const a = r.int(40, 90);
      figure = `<path d='M0 200 L${a} 60 L${a + 70} 200 Z' fill='${soft}'/><path d='M${a - 10} 200 L${a + 80} 90 L200 200 Z' fill='${ink}'/>`;
      break;
    }
    default: {
      const w = r.int(18, 34);
      figure = `<path d='M30 100 a70 70 0 0 1 140 0 h-${w} a${70 - w} ${70 - w} 0 0 0 -${140 - 2 * w} 0 Z' fill='${ink}'/><path d='M30 108 h${w} a${70 - w} ${70 - w} 0 0 0 ${140 - 2 * w} 0 h${w} a70 70 0 0 1 -140 0 Z' fill='${soft}'/>`;
    }
  }
  const svg = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 200 200'><rect width='200' height='200' fill='${bg}'/>${figure}</svg>`;
  return 'data:image/svg+xml,' + svg.replace(/#/g, '%23').replace(/</g, '%3C').replace(/>/g, '%3E');
}

export interface Library {
  artists: Artist[];
  albums: Album[];
  tracks: Track[];
  /** track indexes per album index, in disc and track order */
  albumTracks: number[][];
  /** album indexes per artist index */
  artistAlbums: number[][];
  /** lower-case "title artist album" per track, for filtering */
  haystack: string[];
}

/** Fixed "today" of the mock, so "recently added" never depends on the real date. */
export const MOCK_NOW = Date.UTC(2026, 11, 1, 9, 0, 0);
const DAY = 86_400_000;

let built: Library | undefined;

export function library(): Library {
  return (built ??= build());
}

function build(): Library {
  const r = createRandom(0x5a17a);
  const artists: Artist[] = [];
  const albums: Album[] = [];
  const tracks: Track[] = [];
  const albumTracks: number[][] = [];
  const artistAlbums: number[][] = [];
  const haystack: string[] = [];
  const usedArtists = new Set<string>();

  while (tracks.length < TRACK_TOTAL) {
    let name = artistName(r);
    while (usedArtists.has(name)) name = artistName(r);
    usedArtists.add(name);
    const artistIndex = artists.length;
    const artist: Artist = {
      id: `local:artist:${artistIndex + 1}`,
      source: 'local',
      name,
      artworkUrl: '',
      albumCount: 0,
      trackCount: 0,
      externalUrl: '',
      albums: [],
    };
    artists.push(artist);
    artistAlbums.push([]);
    const genre = r.pick(genres);
    const albumCount = r.chance(0.5) ? r.int(1, 3) : r.int(3, 9);
    const usedTitles = new Set<string>();

    for (let a = 0; a < albumCount && tracks.length < TRACK_TOTAL; a++) {
      let title = albumTitle(r);
      while (usedTitles.has(title)) title = albumTitle(r);
      usedTitles.add(title);
      const albumIndex = albums.length;
      const roll = r.next();
      const format = formatTable.find(([share]) => roll < share)![1];
      const year = r.int(1962, 2026);
      const discs = r.chance(0.08) ? 2 : 1;
      const count = Math.min(r.int(7, 16) + (discs === 2 ? 6 : 0), TRACK_TOTAL - tracks.length);
      // Most albums arrived long ago; a tail arrived in the last weeks.
      const addedAt = MOCK_NOW - Math.floor(r.next() ** 3 * 1100 * DAY) - r.int(0, DAY);
      const artworkUrl = artworkFor(albumIndex + 1);
      const album: Album = {
        id: `local:album:${albumIndex + 1}`,
        source: 'local',
        title,
        artists: [{ id: artist.id, name }],
        year,
        trackCount: count,
        durationMs: 0,
        artworkUrl,
        format,
        externalUrl: '',
        addedAt,
        tracks: [],
      };
      const indexes: number[] = [];
      const perDisc = Math.ceil(count / discs);
      for (let t = 0; t < count; t++) {
        const durationMs = r.int(100, 570) * 1000 + r.int(0, 999);
        const trackTitleText = trackTitle(r);
        const track: Track = {
          id: `local:track:${tracks.length + 1}`,
          source: 'local',
          title: trackTitleText,
          artists: album.artists,
          album: { id: album.id, title },
          albumArtist: name,
          durationMs,
          trackNumber: (t % perDisc) + 1,
          discNumber: Math.floor(t / perDisc) + 1,
          year,
          genre,
          artworkUrl,
          explicit: r.chance(0.03),
          format,
          externalUrl: '',
          playable: true,
          addedAt,
        };
        album.durationMs += durationMs;
        indexes.push(tracks.length);
        tracks.push(track);
        haystack.push(`${trackTitleText} ${name} ${title}`.toLowerCase());
      }
      albums.push(album);
      albumTracks.push(indexes);
      artistAlbums[artistIndex].push(albumIndex);
      artist.albumCount++;
      artist.trackCount += count;
    }
  }
  return { artists, albums, tracks, albumTracks, artistAlbums, haystack };
}

/** Compares lower-cased ASCII keys; the generated names need nothing cleverer. */
export function byText(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

/** Sort key without a leading article, as music libraries sort. */
export function sortKey(text: string): string {
  return text.toLowerCase().replace(/^the /, '');
}
