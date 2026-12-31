// What is playing. The backend owns the truth and sends it as events; this store holds the
// last state and queue, and offers the transport calls with errors routed to the banner.
import { api, type OutputDevice, type PlaybackState, type PlayRequest, type Queue, type RepeatMode } from '$lib/api';
import { latest } from '$lib/latest';
import { createPositionTicker } from '$lib/position';
import { spotifyPlaybackProblem } from './spotify.svelte';
import { ui } from './ui.svelte';

const noDevice: OutputDevice = {
  id: '',
  name: '',
  kind: 'unknown',
  isDefault: true,
  sampleRates: [],
  maxBitDepth: 0,
  bluetooth: null,
};

const idle: PlaybackState = {
  source: '',
  status: 'stopped',
  track: null,
  positionMs: 0,
  positionAt: 0,
  durationMs: 0,
  volume: 1,
  muted: false,
  shuffle: false,
  repeat: 'off',
  canNext: false,
  canPrevious: false,
  canSeek: false,
  signalPath: {
    source: null,
    output: { sampleRate: 0, bitDepth: 0, channels: 0, exclusive: false },
    bitPerfect: false,
    reasons: [],
    device: noDevice,
    quality: '',
  },
  error: '',
};

const emptyQueue: Queue = { source: '', previous: [], current: null, upcoming: [], editable: false };

/** One frame loop for everything that shows the position; idle unless playing and visible. */
export const ticker = createPositionTicker();

class Player {
  state = $state.raw<PlaybackState>(idle);
  queue = $state.raw<Queue>(emptyQueue);
  devices = $state.raw<OutputDevice[]>([]);

  get playing() {
    return this.state.status === 'playing' || this.state.status === 'buffering';
  }
  get track() {
    return this.state.track;
  }
  /** The device in use, as the signal path reports it. */
  get device() {
    const device = this.state.signalPath.device;
    const live = this.devices.find((candidate) => device.id !== '' && candidate.id === device.id);
    return live?.bluetooth ? { ...device, kind: live.kind, bluetooth: live.bluetooth } : device;
  }

  get signalPath() {
    const path = this.state.signalPath;
    const device = this.device;
    if (device.kind !== 'bluetooth' || !path.quality || path.reasons.includes('bluetooth')) return { ...path, device };
    return { ...path, device, bitPerfect: false, reasons: [...path.reasons, 'bluetooth'] };
  }

  setState(next: PlaybackState) {
    const previous = this.state;
    this.state = next;
    ticker.setState(next);
    // A new playback error is told once, with a way to try again.
    if (next.error && next.error !== previous.error) ui.report(next.error, () => this.resume());
  }

  /** Runs a call and shows its failure instead of losing it. */
  private run(call: () => Promise<unknown>, retry = true) {
    call().catch((error) => ui.report(error, retry ? () => this.run(call, false) : undefined));
  }

  play(request: Partial<PlayRequest>) {
    if (request.contextId?.startsWith('spotify:')) {
      const problem = spotifyPlaybackProblem();
      if (problem) return ui.report(problem);
    }
    this.run(() =>
      api.player.play({ contextId: '', trackId: '', trackIds: [], startIndex: 0, shuffle: null, ...request }),
    );
  }
  togglePlay = () => this.run(() => api.player.togglePlay());
  resume = () => this.run(() => api.player.resume());
  next = () => this.run(() => api.player.next());
  previous = () => this.run(() => api.player.previous());
  private sendSeek = latest((positionMs: number) => api.player.seek(positionMs));
  private sendVolume = latest((volume: number) => api.player.setVolume(volume));
  /** the volume asked for and not confirmed yet, so quick key presses add up */
  private wantedVolume: number | null = null;
  seek = (positionMs: number) => this.run(() => this.sendSeek(Math.round(positionMs)));
  setVolume = (volume: number) => {
    const wanted = Math.max(0, Math.min(1, volume));
    this.wantedVolume = wanted;
    this.run(() =>
      this.sendVolume(wanted).finally(() => {
        if (this.wantedVolume === wanted) this.wantedVolume = null;
      }),
    );
  };
  nudgeVolume = (step: number) =>
    this.setVolume(Math.round(((this.wantedVolume ?? this.state.volume) + step) * 20) / 20);
  toggleMute = () => this.run(() => api.player.setMuted(!this.state.muted));
  toggleShuffle = () => this.run(() => api.player.setShuffle(!this.state.shuffle));
  cycleRepeat = () => {
    const order: RepeatMode[] = ['off', 'all', 'one'];
    const next = order[(order.indexOf(this.state.repeat) + 1) % order.length];
    this.run(() => api.player.setRepeat(next));
  };
  playNext = (trackIds: string[]) => this.run(() => api.player.enqueueNext(trackIds));
  addToQueue = (trackIds: string[]) => this.run(() => api.player.enqueueLast(trackIds));
  removeFromQueue = (uid: string) => this.run(() => api.player.removeFromQueue(uid));
  moveInQueue = (uid: string, toIndex: number) => this.run(() => api.player.moveInQueue(uid, toIndex));
  clearQueue = () => this.run(() => api.player.clearQueue());
  setDevice = (id: string) => this.run(() => api.output.setDevice(id));
  setBluetoothCodec = (deviceId: string, codecId: string) =>
    this.run(() => api.output.setBluetoothCodec(deviceId, codecId));
  setLdacQuality = (deviceId: string, quality: string) =>
    this.run(() => api.output.setLdacQuality(deviceId, quality));
}

export const player = new Player();

export async function loadPlayer(): Promise<void> {
  // An event that arrives while the first answers are on their way is newer than they are.
  const seen = { state: false, queue: false, devices: false };
  api.events.on('player:state', (s) => {
    seen.state = true;
    player.setState(s);
  });
  api.events.on('player:queue', (q) => {
    seen.queue = true;
    player.queue = q;
  });
  api.events.on('output:changed', (d) => {
    seen.devices = true;
    player.devices = d;
  });
  // Not waited for: a sound system that does not answer must not hold up the rest.
  api.output
    .devices()
    .then((devices) => {
      if (!seen.devices) player.devices = devices;
    })
    .catch((error) => ui.report(error));
  const [state, queue] = await Promise.all([api.player.state(), api.player.queue()]);
  if (!seen.state) player.setState(state);
  if (!seen.queue) player.queue = queue;
}
