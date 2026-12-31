import { api, type SpotifyStatus } from '$lib/api';

export const spotify = $state({
  status: null as SpotifyStatus | null,
  error: null as unknown,
});

let revision = 0;

export async function refreshSpotify() {
  const before = revision;
  try {
    const status = await api.spotify.status();
    if (before === revision) spotify.status = status;
    spotify.error = null;
  } catch (error) {
    if (before === revision) spotify.error = error;
  }
}

export function listenToSpotify() {
  const off = api.events.on('spotify:status', (status) => {
    revision++;
    spotify.status = status;
    spotify.error = null;
  });
  void refreshSpotify();
  return off;
}

/**
 * Why Spotify cannot be played right now, in words for the user; '' when it can. An unknown
 * subscription is not a reason: Spotify settles that on the first playback.
 */
export function spotifyPlaybackProblem(): string {
  const status = spotify.status;
  if (!status?.loggedIn) return status?.error || 'Sign in to Spotify in Spotify Setup first.';
  if (status.user?.product && status.user.product !== 'premium') return 'Spotify playback needs Spotify Premium.';
  if (!status.soloistRunning) return status.error || 'Soloist is not running. Check it in Spotify Setup.';
  if (!status.deviceLoggedIn) {
    return `Soloist is not paired yet. Open Spotify on a device on the same network and choose “${status.deviceName || 'Swara'}” in its device picker.`;
  }
  return '';
}

export const canPlaySpotify = () => spotifyPlaybackProblem() === '';
