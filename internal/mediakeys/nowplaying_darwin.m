//go:build darwin && cgo

// macOS "Now Playing": MPNowPlayingInfoCenter shows the track in Control
// Centre and on the lock screen, MPRemoteCommandCenter delivers the media
// keys and headset buttons. Both are process-wide and want the main queue,
// which the application's run loop serves.

#import <AppKit/AppKit.h>
#import <Foundation/Foundation.h>
#import <MediaPlayer/MediaPlayer.h>

#include "nowplaying_darwin.h"

// Implemented in Go (nowplaying_darwin.go).
extern void swaraMediaCommand(int kind, double value);

// Main queue only.
static NSMutableArray<NSArray *> *gTargets;  // (command, target) pairs, to remove them again
static NSString *gArtworkKey;                // which picture gArtwork is (or will be)
static MPMediaItemArtwork *gArtwork API_AVAILABLE(macos(10.13.2));

static NSString *text(const char *utf8) {
	NSString *s = utf8 ? [NSString stringWithUTF8String:utf8] : nil;
	return s ?: @"";
}

API_AVAILABLE(macos(10.12.2))
static void addHandler(MPRemoteCommand *command, int kind) {
	id target = [command addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *event) {
		double value = 0;
		if ([event isKindOfClass:[MPChangePlaybackPositionCommandEvent class]]) {
			value = ((MPChangePlaybackPositionCommandEvent *)event).positionTime;
		}
		swaraMediaCommand(kind, value);
		return MPRemoteCommandHandlerStatusSuccess;
	}];
	command.enabled = YES;
	[gTargets addObject:@[command, target]];
}

void swaraNowPlayingStart(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (@available(macOS 10.13.2, *)) {
			if (gTargets != nil) {
				return;
			}
			gTargets = [NSMutableArray array];
			MPRemoteCommandCenter *center = [MPRemoteCommandCenter sharedCommandCenter];
			addHandler(center.playCommand, SwaraCommandPlay);
			addHandler(center.pauseCommand, SwaraCommandPause);
			addHandler(center.togglePlayPauseCommand, SwaraCommandToggle);
			addHandler(center.stopCommand, SwaraCommandStop);
			addHandler(center.nextTrackCommand, SwaraCommandNext);
			addHandler(center.previousTrackCommand, SwaraCommandPrevious);
			addHandler(center.changePlaybackPositionCommand, SwaraCommandSeekTo);
		}
	});
}

// loadArtwork reads the picture away from the main queue (a file, or an
// image address the system fetches into memory) and adds it to what is
// showing, unless another track has started meanwhile.
API_AVAILABLE(macos(10.13.2))
static void loadArtwork(NSString *key, BOOL isFile) {
	dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
		NSImage *image = nil;
		if (isFile) {
			image = [[NSImage alloc] initWithContentsOfFile:key];
		} else {
			NSURL *url = [NSURL URLWithString:key];
			if (url != nil) {
				image = [[NSImage alloc] initWithContentsOfURL:url];
			}
		}
		if (image == nil) {
			return;
		}
		MPMediaItemArtwork *artwork = [[MPMediaItemArtwork alloc] initWithBoundsSize:image.size
		                                                              requestHandler:^NSImage *(CGSize size) {
			return image;
		}];
		dispatch_async(dispatch_get_main_queue(), ^{
			if (gArtworkKey == nil || ![gArtworkKey isEqualToString:key]) {
				return;
			}
			gArtwork = artwork;
			MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
			NSMutableDictionary *info = [center.nowPlayingInfo mutableCopy];
			if (info != nil) {
				info[MPMediaItemPropertyArtwork] = artwork;
				center.nowPlayingInfo = info;
			}
		});
	});
}

void swaraNowPlayingUpdate(const SwaraNowPlaying *src) {
	// Go's threads have no autorelease pool of their own.
	@autoreleasepool {
	// Everything is copied here: the strings belong to Go and are freed when
	// this function returns.
	BOOL hasTrack = src->hasTrack != 0;
	BOOL canNext = src->canNext != 0, canPrevious = src->canPrevious != 0, canSeek = src->canSeek != 0;
	int status = src->status;
	double duration = src->duration, position = src->position;
	NSString *title = text(src->title), *artist = text(src->artist), *album = text(src->album);
	NSString *artworkFile = text(src->artworkFile), *artworkURL = text(src->artworkURL);

	dispatch_async(dispatch_get_main_queue(), ^{
		if (@available(macOS 10.13.2, *)) {
			MPRemoteCommandCenter *commands = [MPRemoteCommandCenter sharedCommandCenter];
			commands.nextTrackCommand.enabled = canNext;
			commands.previousTrackCommand.enabled = canPrevious;
			commands.changePlaybackPositionCommand.enabled = canSeek;

			MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
			if (!hasTrack) {
				gArtworkKey = nil;
				gArtwork = nil;
				center.nowPlayingInfo = nil;
				center.playbackState = MPNowPlayingPlaybackStateStopped;
				return;
			}

			NSMutableDictionary *info = [NSMutableDictionary dictionary];
			info[MPNowPlayingInfoPropertyMediaType] = @(MPNowPlayingInfoMediaTypeAudio);
			info[MPMediaItemPropertyTitle] = title;
			if (artist.length > 0) {
				info[MPMediaItemPropertyArtist] = artist;
			}
			if (album.length > 0) {
				info[MPMediaItemPropertyAlbumTitle] = album;
			}
			if (duration > 0) {
				info[MPMediaItemPropertyPlaybackDuration] = @(duration);
			}
			// The system moves the position on by itself from these two.
			info[MPNowPlayingInfoPropertyElapsedPlaybackTime] = @(position);
			info[MPNowPlayingInfoPropertyPlaybackRate] = @(status == SwaraPlaying ? 1.0 : 0.0);

			BOOL isFile = artworkFile.length > 0;
			NSString *key = isFile ? artworkFile : artworkURL;
			BOOL samePicture = gArtworkKey != nil && [gArtworkKey isEqualToString:key];
			if (samePicture && gArtwork != nil) {
				info[MPMediaItemPropertyArtwork] = gArtwork;
			}
			center.nowPlayingInfo = info;
			switch (status) {
			case SwaraPlaying:
				center.playbackState = MPNowPlayingPlaybackStatePlaying;
				break;
			case SwaraPaused:
				center.playbackState = MPNowPlayingPlaybackStatePaused;
				break;
			default:
				center.playbackState = MPNowPlayingPlaybackStateStopped;
			}
			if (!samePicture) {
				gArtwork = nil;
				gArtworkKey = key.length > 0 ? key : nil;
				if (gArtworkKey != nil) {
					loadArtwork(key, isFile);
				}
			}
		}
	});
	}
}

void swaraNowPlayingStop(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (@available(macOS 10.13.2, *)) {
			for (NSArray *pair in gTargets) {
				[(MPRemoteCommand *)pair[0] removeTarget:pair[1]];
			}
			gTargets = nil;
			gArtworkKey = nil;
			gArtwork = nil;
			MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
			center.nowPlayingInfo = nil;
			center.playbackState = MPNowPlayingPlaybackStateStopped;
		}
	});
}
