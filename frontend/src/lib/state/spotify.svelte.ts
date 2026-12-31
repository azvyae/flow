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

export function canPlaySpotify() {
  const status = spotify.status;
  return Boolean(status?.loggedIn && status.user?.product === 'premium' && status.soloistRunning && status.deviceLoggedIn);
}
