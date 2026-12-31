import { expect, it } from 'vitest';
import type { SpotifyStatus } from '$lib/api';
import { canPlaySpotify, spotify, spotifyPlaybackProblem } from './spotify.svelte';

const ready: SpotifyStatus = {
  configured: true,
  clientId: 'client',
  soloistPath: '/soloist',
  soloistFound: true,
  soloistVersion: '2.1',
  soloistExpiresAt: 0,
  soloistRunning: true,
  loggedIn: true,
  user: { id: 'u', displayName: 'U', product: '', imageUrl: '' },
  deviceName: 'Den',
  deviceLoggedIn: true,
  deviceActive: false,
  error: '',
};

it('allows playback when Spotify does not say what the subscription is', () => {
  spotify.status = ready;
  expect(canPlaySpotify()).toBe(true);
  spotify.status = { ...ready, user: null };
  expect(canPlaySpotify()).toBe(true);
});

it('says why Spotify cannot be played', () => {
  spotify.status = null;
  expect(spotifyPlaybackProblem()).toContain('Sign in');
  spotify.status = { ...ready, user: { ...ready.user!, product: 'free' } };
  expect(spotifyPlaybackProblem()).toContain('Premium');
  spotify.status = { ...ready, soloistRunning: false, error: 'This Soloist build has expired.' };
  expect(spotifyPlaybackProblem()).toBe('This Soloist build has expired.');
  spotify.status = { ...ready, deviceLoggedIn: false };
  expect(spotifyPlaybackProblem()).toContain('“Den”');
});
