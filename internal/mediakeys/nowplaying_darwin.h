// What the Go side tells the Objective-C side to show. Shared by
// nowplaying_darwin.go and nowplaying_darwin.m so the two cannot drift apart.

#ifndef SWARA_NOWPLAYING_DARWIN_H
#define SWARA_NOWPLAYING_DARWIN_H

// Playback status.
enum {
	SwaraStopped = 0,
	SwaraPlaying = 1,
	SwaraPaused  = 2,
};

// Commands sent back to Go.
enum {
	SwaraCommandPlay = 0,
	SwaraCommandPause,
	SwaraCommandToggle,
	SwaraCommandStop,
	SwaraCommandNext,
	SwaraCommandPrevious,
	SwaraCommandSeekTo, // value: position in seconds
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
} SwaraNowPlaying;

// All three return at once; the work happens on the main queue.
void swaraNowPlayingStart(void);
void swaraNowPlayingUpdate(const SwaraNowPlaying *info);
void swaraNowPlayingStop(void);

#endif
