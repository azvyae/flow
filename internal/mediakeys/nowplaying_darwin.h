// What the Go side tells the Objective-C side to show. Shared by
// nowplaying_darwin.go and nowplaying_darwin.m so the two cannot drift apart.

#ifndef FLOW_NOWPLAYING_DARWIN_H
#define FLOW_NOWPLAYING_DARWIN_H

// Playback status.
enum {
	FlowStopped = 0,
	FlowPlaying = 1,
	FlowPaused  = 2,
};

// Commands sent back to Go.
enum {
	FlowCommandPlay = 0,
	FlowCommandPause,
	FlowCommandToggle,
	FlowCommandStop,
	FlowCommandNext,
	FlowCommandPrevious,
	FlowCommandSeekTo, // value: position in seconds
};

typedef struct {
	int hasTrack;
	int status;
	int canNext;
	int canPrevious;
	int canSeek;
	double duration;         // seconds, 0 = unknown
	double position;         // seconds, at the moment of the call
	const char *title;       // UTF-8, never NULL
	const char *artist;      // "" = none
	const char *album;       // "" = none
	const char *artworkFile; // path of an image file, "" = none
	const char *artworkURL;  // https address of an image, "" = none
} FlowNowPlaying;

// All three return at once; the work happens on the main queue.
void flowNowPlayingStart(void);
void flowNowPlayingUpdate(const FlowNowPlaying *info);
void flowNowPlayingStop(void);

#endif
