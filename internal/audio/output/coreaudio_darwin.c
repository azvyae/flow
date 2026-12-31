//go:build darwin && cgo

#include "coreaudio_darwin.h"

#include <AudioUnit/AudioUnit.h>
#include <Block.h>
#include <CoreFoundation/CoreFoundation.h>
#include <dispatch/dispatch.h>
#include <errno.h>
#include <fcntl.h>
#include <mach/mach_time.h>
#include <stdbool.h>
#include <stdlib.h>
#include <unistd.h>

#define SYS kAudioObjectSystemObject
#define MAIN kAudioObjectPropertyElementMain
#define GLOBAL kAudioObjectPropertyScopeGlobal
#define OUTPUT kAudioObjectPropertyScopeOutput

static AudioObjectPropertyAddress property(UInt32 selector, UInt32 scope, UInt32 element) {
	return (AudioObjectPropertyAddress){selector, scope, element};
}

static OSStatus get(AudioObjectID id, AudioObjectPropertyAddress addr, void *value, UInt32 size) {
	return AudioObjectGetPropertyData(id, &addr, 0, NULL, &size, value);
}

static OSStatus set(AudioObjectID id, AudioObjectPropertyAddress addr, const void *value, UInt32 size) {
	return AudioObjectSetPropertyData(id, &addr, 0, NULL, size, value);
}

static OSStatus get_array(AudioObjectID id, AudioObjectPropertyAddress addr, void **out, UInt32 *size) {
	*out = NULL;
	*size = 0;
	// A USB device or stream may be added between the size and data calls.
	for (unsigned attempt = 0; attempt < 3; attempt++) {
		OSStatus err = AudioObjectGetPropertyDataSize(id, &addr, 0, NULL, size);
		if (err || !*size)
			return err;
		void *data = malloc(*size);
		if (!data)
			return kAudio_MemFullError;
		err = AudioObjectGetPropertyData(id, &addr, 0, NULL, size, data);
		if (!err) {
			*out = data;
			return noErr;
		}
		free(data);
		if (err != kAudioHardwareBadPropertySizeError)
			return err;
	}
	return kAudioHardwareBadPropertySizeError;
}

OSStatus ca_devices(AudioDeviceID **ids, size_t *count) {
	UInt32 bytes;
	void *data;
	OSStatus err = get_array(SYS, property(kAudioHardwarePropertyDevices, GLOBAL, MAIN), &data, &bytes);
	*ids = data;
	*count = err ? 0 : bytes / sizeof(**ids);
	return err;
}

AudioDeviceID ca_default(void) {
	AudioDeviceID id = kAudioObjectUnknown;
	get(SYS, property(kAudioHardwarePropertyDefaultOutputDevice, GLOBAL, MAIN), &id, sizeof(id));
	return id;
}

static char *string_property(AudioObjectID id, UInt32 selector) {
	CFStringRef value = NULL;
	if (get(id, property(selector, GLOBAL, MAIN), &value, sizeof(value)) || !value)
		return NULL;
	CFIndex length = CFStringGetMaximumSizeForEncoding(CFStringGetLength(value), kCFStringEncodingUTF8);
	char *result = length >= 0 ? malloc((size_t)length + 1) : NULL;
	if (result && !CFStringGetCString(value, result, length + 1, kCFStringEncodingUTF8)) {
		free(result);
		result = NULL;
	}
	CFRelease(value);
	return result;
}

char *ca_uid(AudioDeviceID id) { return string_property(id, kAudioDevicePropertyDeviceUID); }
char *ca_name(AudioDeviceID id) { return string_property(id, kAudioObjectPropertyName); }

const char *ca_kind(AudioDeviceID id) {
	UInt32 transport = 0;
	get(id, property(kAudioDevicePropertyTransportType, GLOBAL, MAIN), &transport, sizeof(transport));
	switch (transport) {
	case kAudioDeviceTransportTypeBuiltIn: {
		UInt32 source = 0;
		// The built-in analog jack can share the device UID with the speakers.
		if (!get(id, property(kAudioDevicePropertyDataSource, OUTPUT, MAIN), &source, sizeof(source)) &&
		    source == 'hdpn')
			return "headphones";
		return "builtin";
	}
	case kAudioDeviceTransportTypeUSB:
		return "usb";
	case kAudioDeviceTransportTypeHDMI:
	case kAudioDeviceTransportTypeDisplayPort:
		return "hdmi";
	case kAudioDeviceTransportTypeBluetooth:
	case kAudioDeviceTransportTypeBluetoothLE:
		return "bluetooth";
	case kAudioDeviceTransportTypeAirPlay:
	case kAudioDeviceTransportTypeAVB:
		return "network";
	case kAudioDeviceTransportTypeVirtual:
	case kAudioDeviceTransportTypeAggregate:
		return "virtual";
	default:
		return "unknown";
	}
}

static bool alive(AudioDeviceID id) {
	UInt32 value = 0;
	return !get(id, property(kAudioDevicePropertyDeviceIsAlive, GLOBAL, MAIN), &value, sizeof(value)) && value != 0;
}

static UInt32 output_channels(AudioDeviceID id) {
	void *data;
	UInt32 bytes, channels = 0;
	if (!get_array(id, property(kAudioDevicePropertyStreamConfiguration, OUTPUT, MAIN), &data, &bytes)) {
		const AudioBufferList *buffers = data;
		if (buffers) {
			for (UInt32 i = 0; i < buffers->mNumberBuffers; i++)
				channels += buffers->mBuffers[i].mNumberChannels;
		}
		free(data);
	}
	return channels;
}

int ca_is_output(AudioDeviceID id) { return alive(id) && output_channels(id) != 0; }

double ca_rate(AudioDeviceID id) {
	Float64 rate = 0;
	get(id, property(kAudioDevicePropertyNominalSampleRate, GLOBAL, MAIN), &rate, sizeof(rate));
	return rate;
}

AudioValueRange *ca_rates(AudioDeviceID id, size_t *count) {
	UInt32 bytes;
	void *data;
	OSStatus err = get_array(id, property(kAudioDevicePropertyAvailableNominalSampleRates, GLOBAL, MAIN), &data, &bytes);
	*count = err ? 0 : bytes / sizeof(AudioValueRange);
	return data;
}

static AudioStreamID *output_streams(AudioDeviceID id, size_t *count) {
	UInt32 bytes;
	void *data;
	OSStatus err = get_array(id, property(kAudioDevicePropertyStreams, OUTPUT, MAIN), &data, &bytes);
	*count = err ? 0 : bytes / sizeof(AudioStreamID);
	return data;
}

static AudioStreamRangedDescription *physical_formats(AudioStreamID id, size_t *count) {
	UInt32 bytes;
	void *data;
	OSStatus err = get_array(id, property(kAudioStreamPropertyAvailablePhysicalFormats, GLOBAL, MAIN), &data, &bytes);
	*count = err ? 0 : bytes / sizeof(AudioStreamRangedDescription);
	return data;
}

static AudioStreamBasicDescription stream_format(AudioStreamID id, UInt32 selector) {
	AudioStreamBasicDescription asbd = {0};
	get(id, property(selector, GLOBAL, MAIN), &asbd, sizeof(asbd));
	return asbd;
}

static AudioStreamBasicDescription unit_format(AudioUnit unit, AudioUnitScope scope) {
	AudioStreamBasicDescription asbd = {0};
	UInt32 size = sizeof(asbd);
	AudioUnitGetProperty(unit, kAudioUnitProperty_StreamFormat, scope, 0, &asbd, &size);
	return asbd;
}

uint32_t ca_max_bits(AudioDeviceID id) {
	uint32_t bits = 0;
	size_t count;
	AudioStreamID *streams = output_streams(id, &count);
	for (size_t i = 0; i < count; i++) {
		size_t n;
		AudioStreamRangedDescription *formats = physical_formats(streams[i], &n);
		AudioStreamBasicDescription current = stream_format(streams[i], kAudioStreamPropertyPhysicalFormat);
		if (current.mFormatID == kAudioFormatLinearPCM && current.mBitsPerChannel > bits)
			bits = current.mBitsPerChannel;
		for (size_t j = 0; j < n; j++) {
			const AudioStreamBasicDescription *f = &formats[j].mFormat;
			if (f->mFormatID == kAudioFormatLinearPCM && f->mBitsPerChannel > bits)
				bits = f->mBitsPerChannel;
		}
		free(formats);
	}
	free(streams);
	return bits;
}

// HAL posts property changes on this queue, outside audio rendering. A
// nonblocking pipe coalesces bursts without putting Go on a HAL thread.
struct ca_listener {
	AudioObjectID object;
	AudioObjectPropertyAddress address;
	unsigned refs;
	struct ca_listener *next;
};

struct ca_monitor {
	dispatch_queue_t queue;
	AudioObjectPropertyListenerBlock changed;
	dispatch_block_t disable;
	struct ca_listener *listeners;
};

static OSStatus add_listener(struct ca_monitor *m, AudioObjectID object, AudioObjectPropertyAddress addr) {
	for (struct ca_listener *l = m->listeners; l; l = l->next) {
		if (l->object == object && !memcmp(&l->address, &addr, sizeof(addr))) {
			l->refs++;
			return noErr;
		}
	}
	struct ca_listener *l = malloc(sizeof(*l));
	if (!l)
		return kAudio_MemFullError;
	OSStatus err = AudioObjectAddPropertyListenerBlock(object, &addr, m->queue, m->changed);
	if (err) {
		free(l);
		return err;
	}
	*l = (struct ca_listener){object, addr, 1, m->listeners};
	m->listeners = l;
	return noErr;
}

static void unlisten(struct ca_monitor *m, AudioObjectID object, AudioObjectPropertyAddress addr) {
	for (struct ca_listener **p = &m->listeners; *p; p = &(*p)->next) {
		struct ca_listener *l = *p;
		if (l->object != object || memcmp(&l->address, &addr, sizeof(addr)))
			continue;
		if (--l->refs == 0) {
			AudioObjectRemovePropertyListenerBlock(object, &addr, m->queue, m->changed);
			*p = l->next;
			free(l);
		}
		return;
	}
}

struct ca_monitor *ca_monitor_open(int fd, OSStatus *status) {
	struct ca_monitor *m = calloc(1, sizeof(*m));
	*status = kAudio_MemFullError;
	if (!m)
		return NULL;
	int flags = fcntl(fd, F_GETFL);
	if (flags == -1 || fcntl(fd, F_SETFL, flags | O_NONBLOCK) == -1) {
		*status = errno;
		free(m);
		return NULL;
	}
	m->queue = dispatch_queue_create("dev.azvya.flow.coreaudio", DISPATCH_QUEUE_SERIAL);
	if (!m->queue) {
		free(m);
		return NULL;
	}
	__block int writer = fd;
	m->changed = Block_copy(^(UInt32 count, const AudioObjectPropertyAddress *addresses) {
		(void)count;
		(void)addresses;
		if (writer >= 0) {
			ssize_t result;
			do {
				result = write(writer, "a", 1);
			} while (result < 0 && errno == EINTR);
		}
	});
	m->disable = Block_copy(^{ writer = -1; });
	if (m->changed && m->disable) {
		*status = add_listener(m, SYS, property(kAudioHardwarePropertyDevices, GLOBAL, MAIN));
		if (!*status)
			*status = add_listener(m, SYS, property(kAudioHardwarePropertyDefaultOutputDevice, GLOBAL, MAIN));
		if (!*status)
			return m;
	}
	ca_monitor_close(m);
	return NULL;
}

void ca_monitor_close(struct ca_monitor *m) {
	// A queued block can outlive its registration. Disable its captured fd
	// on the same queue before Go closes the pipe.
	if (m->disable)
		dispatch_sync(m->queue, m->disable);
	while (m->listeners) {
		struct ca_listener *l = m->listeners;
		m->listeners = l->next;
		AudioObjectRemovePropertyListenerBlock(l->object, &l->address, m->queue, m->changed);
		free(l);
	}
	if (m->changed)
		Block_release(m->changed);
	if (m->disable)
		Block_release(m->disable);
	dispatch_release(m->queue);
	free(m);
}

struct ca_stream {
	struct flow_rt rt;
	struct ca_monitor *monitor;
	AudioDeviceID device;
	AudioStreamID *streams;
	size_t stream_count;
	AudioStreamID direct_stream;
	AudioDeviceIOProcID io;
	AudioUnit hal, converter;
	bool hog, started, watched;
	bool restore_rate, restore_physical, restore_virtual;
	double source_rate, graph_rate, converter_latency, ticks_per_second;
	uint64_t hardware_latency;
	void *scratch;
	UInt32 scratch_frames;
	double old_rate;
	AudioStreamBasicDescription direct_format, old_physical, old_virtual;
	uint64_t end_tick, stopped_delay;
	UInt32 cycle_got;
};

static uint32_t encoding(AudioStreamBasicDescription f) {
	if (f.mFormatID != kAudioFormatLinearPCM || f.mFramesPerPacket != 1 || !f.mChannelsPerFrame ||
	    f.mBytesPerPacket != f.mBytesPerFrame ||
	    f.mBytesPerFrame % f.mChannelsPerFrame ||
	    (f.mFormatFlags & (kAudioFormatFlagIsBigEndian | kAudioFormatFlagIsNonInterleaved)) ||
	    (f.mFormatFlags & kLinearPCMFormatFlagsSampleFractionMask))
		return 0;
	UInt32 bytes = f.mBytesPerFrame / f.mChannelsPerFrame;
	if (f.mFormatFlags & kAudioFormatFlagIsFloat)
		return f.mBitsPerChannel == 32 && bytes == 4 ? FLOW_F32 : 0;
	if (!(f.mFormatFlags & kAudioFormatFlagIsSignedInteger))
		return 0;
	// The renderer writes left-aligned full-width words. This also covers
	// e.g. 24 valid bits in a high-aligned 32-bit transport word.
	if (f.mBitsPerChannel != bytes * 8 && !(f.mFormatFlags & kAudioFormatFlagIsAlignedHigh))
		return 0;
	switch (bytes) {
	case 2: return FLOW_S16;
	case 3: return FLOW_S24;
	case 4: return FLOW_S32;
	default: return 0;
	}
}

static bool same_format(AudioStreamBasicDescription a, AudioStreamBasicDescription b) {
	return a.mSampleRate == b.mSampleRate && a.mFormatID == b.mFormatID &&
	       (a.mFormatFlags & ~(kAudioFormatFlagsAreAllClear | kAudioFormatFlagIsNonMixable)) ==
	           (b.mFormatFlags & ~(kAudioFormatFlagsAreAllClear | kAudioFormatFlagIsNonMixable)) &&
	       a.mBytesPerPacket == b.mBytesPerPacket && a.mFramesPerPacket == b.mFramesPerPacket &&
	       a.mBytesPerFrame == b.mBytesPerFrame && a.mChannelsPerFrame == b.mChannelsPerFrame &&
	       a.mBitsPerChannel == b.mBitsPerChannel;
}

static bool holds(AudioStreamBasicDescription f, const struct ca_config *cfg) {
	uint32_t enc = encoding(f);
	return enc && f.mSampleRate == cfg->rate && f.mChannelsPerFrame == cfg->channels &&
	       (cfg->is_float ? enc == FLOW_F32 || (cfg->processed && f.mBitsPerChannel >= 24) :
		enc == FLOW_F32 ? cfg->bits <= 24 : cfg->bits <= f.mBitsPerChannel);
}

static OSStatus set_rate(AudioDeviceID id, double rate) {
	if (ca_rate(id) == rate)
		return noErr;
	OSStatus err = set(id, property(kAudioDevicePropertyNominalSampleRate, GLOBAL, MAIN), &rate, sizeof(rate));
	if (err)
		return err;
	// Certain external DACs complete a clock change asynchronously.
	for (unsigned i = 0; i < 200; i++) {
		if (ca_rate(id) == rate)
			return noErr;
		usleep(5000);
	}
	return kAudioHardwareIllegalOperationError;
}

// A physical format's mixability decides whether IOProcs see integers or
// float32, and the HAL can report it later than the rest of the format.
static bool format_applied(AudioStreamID id, UInt32 selector, AudioStreamBasicDescription format) {
	AudioStreamBasicDescription now = stream_format(id, selector);
	return same_format(now, format) &&
	       (selector != kAudioStreamPropertyPhysicalFormat ||
	        !((now.mFormatFlags ^ format.mFormatFlags) & kAudioFormatFlagIsNonMixable));
}

static OSStatus set_format(AudioStreamID id, UInt32 selector, AudioStreamBasicDescription format) {
	if (format_applied(id, selector, format))
		return noErr;
	OSStatus err = set(id, property(selector, GLOBAL, MAIN), &format, sizeof(format));
	if (err)
		return err;
	unsigned tries = selector == kAudioStreamPropertyPhysicalFormat ? 200 : 50;
	for (unsigned i = 0; i < tries; i++) {
		if (format_applied(id, selector, format))
			return noErr;
		usleep(5000);
	}
	return kAudioHardwareIllegalOperationError;
}

static void time_block(struct ca_stream *s, const AudioTimeStamp *ts, UInt32 frames, double latency) {
	if (ts->mFlags & kAudioTimeStampHostTimeValid) {
		uint64_t end = ts->mHostTime + (uint64_t)((frames / s->graph_rate + latency) * s->ticks_per_second) + __atomic_load_n(&s->hardware_latency, __ATOMIC_RELAXED);
		__atomic_store_n(&s->end_tick, end, __ATOMIC_RELAXED);
	}
}

static OSStatus direct_render(AudioDeviceID id, const AudioTimeStamp *now, const AudioBufferList *input,
                              const AudioTimeStamp *input_time, AudioBufferList *output,
                              const AudioTimeStamp *time, void *ref) {
	(void)id;
	(void)now;
	(void)input;
	(void)input_time;
	struct ca_stream *s = ref;
	// HAL prezeros every buffer. If the format was changed underneath us,
	// leave the output silent until the property notification reopens it.
	if (output->mNumberBuffers != 1)
		return noErr;
	AudioBuffer *b = &output->mBuffers[0];
	UInt32 stride = s->direct_format.mBytesPerFrame;
	if (!b->mData || b->mNumberChannels != s->rt.channels || b->mDataByteSize % stride)
		return noErr;
	UInt32 got = flow_rt_render(&s->rt, b->mData, b->mDataByteSize / stride);
	if (got)
		time_block(s, time, got, 0);
	return noErr;
}

static pid_t hog_owner(AudioDeviceID id) {
	pid_t owner = -2;
	get(id, property(kAudioDevicePropertyHogMode, GLOBAL, MAIN), &owner, sizeof(owner));
	return owner;
}

static OSStatus open_exclusive(struct ca_stream *s, const struct ca_config *cfg, const char **op) {
	*op = "take exclusive control of the device";
	pid_t owner = hog_owner(s->device);
	if (owner != -1)
		return kAudioHardwareIllegalOperationError;
	owner = getpid();
	OSStatus err = set(s->device, property(kAudioDevicePropertyHogMode, GLOBAL, MAIN), &owner, sizeof(owner));
	s->hog = hog_owner(s->device) == getpid();
	if (err || !s->hog)
		return err ? err : kAudioHardwareIllegalOperationError;

	*op = "find a native PCM layout matching the source";
	if (s->stream_count != 1 || output_channels(s->device) != cfg->channels)
		return kAudioHardwareUnsupportedOperationError;
	s->direct_stream = s->streams[0];

	s->old_rate = ca_rate(s->device);
	s->old_physical = stream_format(s->direct_stream, kAudioStreamPropertyPhysicalFormat);
	s->old_virtual = stream_format(s->direct_stream, kAudioStreamPropertyVirtualFormat);
	if (!s->old_rate || !s->old_physical.mFormatID || !s->old_virtual.mFormatID)
		return kAudioHardwareUnsupportedOperationError;

	*op = "set the device to the source sample rate";
	s->restore_rate = s->old_rate != cfg->rate;
	s->restore_physical = s->restore_virtual = s->restore_rate;
	err = set_rate(s->device, cfg->rate);
	if (err)
		return err;

	*op = "find a native PCM format that preserves the source";
	AudioStreamBasicDescription physical = stream_format(s->direct_stream, kAudioStreamPropertyPhysicalFormat);
	AudioStreamBasicDescription virtual = stream_format(s->direct_stream, kAudioStreamPropertyVirtualFormat);
	if (!holds(physical, cfg) || !same_format(virtual, physical)) {
		// Only a non-mixable physical format gives IOProcs the device's own
		// integers. With a mixable one the HAL insists on float32.
		size_t count;
		AudioStreamRangedDescription *formats = physical_formats(s->direct_stream, &count);
		AudioStreamBasicDescription best = {0};
		for (size_t i = 0; i < count; i++) {
			AudioStreamBasicDescription candidate = formats[i].mFormat;
			if (cfg->rate < formats[i].mSampleRateRange.mMinimum || cfg->rate > formats[i].mSampleRateRange.mMaximum)
				continue;
			candidate.mSampleRate = cfg->rate;
			if (!holds(candidate, cfg))
				continue;
			UInt32 direct = candidate.mFormatFlags & kAudioFormatFlagIsNonMixable;
			UInt32 best_direct = best.mFormatFlags & kAudioFormatFlagIsNonMixable;
			if (!best.mFormatID || direct > best_direct ||
			    (direct == best_direct && candidate.mBitsPerChannel < best.mBitsPerChannel))
				best = candidate;
		}
		free(formats);
		if (!holds(physical, cfg) && !best.mFormatID)
			return kAudioHardwareUnsupportedOperationError;
		if (!holds(physical, cfg) || (best.mFormatFlags & kAudioFormatFlagIsNonMixable)) {
			*op = "apply the native PCM format";
			s->restore_physical = s->restore_virtual = true;
			if ((err = set_format(s->direct_stream, kAudioStreamPropertyPhysicalFormat, best)))
				return err;
			physical = stream_format(s->direct_stream, kAudioStreamPropertyPhysicalFormat);
		}
	}

	*op = "bypass conversion between the HAL and device";
	virtual = stream_format(s->direct_stream, kAudioStreamPropertyVirtualFormat);
	// The virtual format follows a non-mixable physical one by itself, but
	// not always at once.
	for (unsigned i = 0; i < 200 && (physical.mFormatFlags & kAudioFormatFlagIsNonMixable) &&
	                     !same_format(virtual, physical); i++) {
		usleep(5000);
		virtual = stream_format(s->direct_stream, kAudioStreamPropertyVirtualFormat);
	}
	if (!same_format(virtual, physical)) {
		s->restore_virtual = true;
		// NonMixable describes a physical stream and need not be accepted as
		// a client flag for the identical virtual PCM layout.
		virtual = physical;
		virtual.mFormatFlags &= ~kAudioFormatFlagIsNonMixable;
		if ((err = set_format(s->direct_stream, kAudioStreamPropertyVirtualFormat, virtual)))
			return err;
	}

	s->direct_format = stream_format(s->direct_stream, kAudioStreamPropertyVirtualFormat);
	s->rt.enc = encoding(s->direct_format);
	s->rt.exact = !cfg->is_float || s->rt.enc == FLOW_F32;
	s->graph_rate = s->direct_format.mSampleRate;
	*op = "register the exclusive output callback";
	return AudioDeviceCreateIOProcID(s->device, direct_render, s, &s->io);
}

static OSStatus source_render(void *ref, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *time,
                              UInt32 bus, UInt32 frames, AudioBufferList *output) {
	(void)time;
	(void)bus;
	struct ca_stream *s = ref;
	UInt32 stride = s->rt.channels * sizeof(float);
	if (output->mNumberBuffers != 1 ||
	    (output->mBuffers[0].mData ? frames > output->mBuffers[0].mDataByteSize / stride : frames > s->scratch_frames))
		return kAudioUnitErr_InvalidPropertyValue;
	AudioBuffer *buffer = &output->mBuffers[0];
	if (!buffer->mData)
		buffer->mData = s->scratch;
	buffer->mDataByteSize = frames * stride;
	UInt32 got = flow_rt_render(&s->rt, buffer->mData, frames);
	s->cycle_got += got;
	if (!got)
		*flags |= kAudioUnitRenderAction_OutputIsSilence;
	return noErr;
}

static OSStatus shared_render(void *ref, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *time,
                              UInt32 bus, UInt32 frames, AudioBufferList *output) {
	struct ca_stream *s = ref;
	s->cycle_got = 0;
	OSStatus err = s->converter
		? AudioUnitRender(s->converter, flags, time, 0, frames, output)
		: source_render(s, flags, time, bus, frames, output);
	if (!err && s->cycle_got)
		time_block(s, time, s->converter ? frames : s->cycle_got, s->converter_latency);
	return err;
}

static OSStatus new_unit(OSType type, OSType subtype, AudioUnit *unit) {
	AudioComponentDescription desc = {type, subtype, kAudioUnitManufacturer_Apple, 0, 0};
	AudioComponent component = AudioComponentFindNext(NULL, &desc);
	return component ? AudioComponentInstanceNew(component, unit) : kAudioUnitErr_FailedInitialization;
}

static AudioStreamBasicDescription float_format(double rate, UInt32 channels) {
	AudioStreamBasicDescription f = {
		.mSampleRate = rate,
		.mFormatID = kAudioFormatLinearPCM,
		.mFormatFlags = kAudioFormatFlagsNativeFloatPacked,
		.mBytesPerPacket = sizeof(float) * channels,
		.mFramesPerPacket = 1,
		.mBytesPerFrame = sizeof(float) * channels,
		.mChannelsPerFrame = channels,
		.mBitsPerChannel = 32,
	};
	return f;
}

static OSStatus set_unit_format(AudioUnit unit, AudioUnitScope scope, AudioStreamBasicDescription format) {
	return AudioUnitSetProperty(unit, kAudioUnitProperty_StreamFormat, scope, 0, &format, sizeof(format));
}

static OSStatus set_callback(AudioUnit unit, AURenderCallback fn, struct ca_stream *s) {
	AURenderCallbackStruct cb = {fn, s};
	return AudioUnitSetProperty(unit, kAudioUnitProperty_SetRenderCallback, kAudioUnitScope_Input, 0, &cb, sizeof(cb));
}

static OSStatus set_channel_map(struct ca_stream *s, UInt32 channels) {
	UInt32 stereo[2] = {1, 2};
	UInt32 dst = unit_format(s->hal, kAudioUnitScope_Output).mChannelsPerFrame;
	if (dst >= 2 && channels <= 2) {
		UInt32 preferred[2];
		if (!get(s->device, property(kAudioDevicePropertyPreferredChannelsForStereo, OUTPUT, MAIN), preferred, sizeof(preferred)) &&
		    preferred[0] > 0 && preferred[0] <= dst && preferred[1] > 0 && preferred[1] <= dst &&
		    preferred[0] != preferred[1]) {
			stereo[0] = preferred[0];
			stereo[1] = preferred[1];
		}
	}
	// AUHAL's default mapping handles equal channel counts and ordinary
	// streams. Set the map only for mono duplication or displaced stereo.
	if (!(dst >= 2 && (channels == 1 || (channels == 2 && (stereo[0] != 1 || stereo[1] != 2)))))
		return noErr;
	SInt32 *map = malloc(sizeof(*map) * dst);
	if (!map)
		return kAudio_MemFullError;
	for (UInt32 i = 0; i < dst; i++)
		map[i] = -1;
	map[stereo[0] - 1] = 0;
	map[stereo[1] - 1] = channels == 1 ? 0 : 1;
	OSStatus err = AudioUnitSetProperty(s->hal, kAudioOutputUnitProperty_ChannelMap, kAudioUnitScope_Output,
	                                    0, map, (UInt32)(sizeof(*map) * dst));
	free(map);
	return err;
}

static OSStatus open_shared(struct ca_stream *s, const struct ca_config *cfg, const char **op) {
	*op = "create a HAL output unit";
	OSStatus err = new_unit(kAudioUnitType_Output, kAudioUnitSubType_HALOutput, &s->hal);
	if (err)
		return err;
	UInt32 enable = 1;
	*op = "enable playback on the HAL output unit";
	if ((err = AudioUnitSetProperty(s->hal, kAudioOutputUnitProperty_EnableIO, kAudioUnitScope_Output,
	                                0, &enable, sizeof(enable))))
		return err;
	*op = "select the device on the HAL output unit";
	if ((err = AudioUnitSetProperty(s->hal, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global,
	                                0, &s->device, sizeof(s->device))))
		return err;

	*op = "read the HAL output format";
	s->graph_rate = unit_format(s->hal, kAudioUnitScope_Output).mSampleRate;
	if (!(s->graph_rate > 0))
		return kAudioUnitErr_FormatNotSupported;
	AudioStreamBasicDescription graph = float_format(s->graph_rate, cfg->channels);
	*op = "set the PCM format accepted by the HAL output unit";
	if ((err = set_unit_format(s->hal, kAudioUnitScope_Input, graph)))
		return err;
	*op = "set the device channel map";
	if ((err = set_channel_map(s, cfg->channels)))
		return err;

	AudioValueRange range = {0};
	UInt32 max_frames = 4096;
	if (!get(s->device, property(kAudioDevicePropertyBufferFrameSizeRange, GLOBAL, MAIN), &range, sizeof(range)) &&
	    range.mMaximum > max_frames && range.mMaximum <= UINT32_MAX)
		max_frames = (UInt32)range.mMaximum;

	s->rt.enc = FLOW_F32;
	s->rt.exact = cfg->is_float || cfg->bits <= 24;
	if (s->source_rate != s->graph_rate) {
		*op = "create the Core Audio sample-rate converter";
		if ((err = new_unit(kAudioUnitType_FormatConverter, kAudioUnitSubType_AUConverter, &s->converter)) ||
		    (err = set_unit_format(s->converter, kAudioUnitScope_Input, float_format(s->source_rate, cfg->channels))) ||
		    (err = set_unit_format(s->converter, kAudioUnitScope_Output, graph)) ||
		    (err = AudioUnitSetProperty(s->converter, kAudioUnitProperty_MaximumFramesPerSlice,
		                                kAudioUnitScope_Global, 0, &max_frames, sizeof(max_frames))) ||
		    (err = set_callback(s->converter, source_render, s)) ||
		    (err = AudioUnitInitialize(s->converter)))
			return err;
		UInt32 size = sizeof(max_frames);
		AudioUnitGetProperty(s->converter, kAudioUnitProperty_MaximumFramesPerSlice, kAudioUnitScope_Global,
		                     0, &max_frames, &size);
		size = sizeof(s->converter_latency);
		AudioUnitGetProperty(s->converter, kAudioUnitProperty_Latency, kAudioUnitScope_Global,
		                     0, &s->converter_latency, &size);
	}
	*op = "allocate the HAL callback buffer";
	s->scratch = calloc(max_frames, graph.mBytesPerFrame);
	if (!s->scratch)
		return kAudio_MemFullError;
	s->scratch_frames = max_frames;
	*op = "initialize the HAL output unit";
	if ((err = set_callback(s->hal, shared_render, s)))
		return err;
	return AudioUnitInitialize(s->hal);
}

static const UInt32 device_global[] = {
	kAudioDevicePropertyDeviceIsAlive, kAudioDevicePropertyNominalSampleRate, kAudioDevicePropertyHogMode,
	kAudioDevicePropertyLatency, kAudioDevicePropertyBufferFrameSize,
};
static const UInt32 device_output[] = {kAudioDevicePropertyStreams, kAudioDevicePropertyStreamConfiguration,
	kAudioDevicePropertyVolumeScalar, kAudioDevicePropertyMute, kAudioDevicePropertyDataSource,
	kAudioDevicePropertyLatency,
};
// Many USB devices have a volume per channel and no main one.
static const UInt32 channel_output[] = {kAudioDevicePropertyVolumeScalar, kAudioDevicePropertyMute};
static const UInt32 stream_global[] = {
	kAudioStreamPropertyPhysicalFormat, kAudioStreamPropertyVirtualFormat, kAudioStreamPropertyLatency,
};

static void watch_properties(struct ca_stream *s, bool add) {
#define WATCH(object, selectors, scope, element) do { \
	for (size_t n = 0; n < sizeof(selectors) / sizeof(*selectors); n++) { \
		AudioObjectPropertyAddress addr = property(selectors[n], scope, element); \
		if (add) { \
			if (AudioObjectHasProperty(object, &addr)) \
				add_listener(s->monitor, object, addr); \
		} else { \
			unlisten(s->monitor, object, addr); \
		} \
	} \
} while (0)
	WATCH(s->device, device_global, GLOBAL, MAIN);
	WATCH(s->device, device_output, OUTPUT, MAIN);
	for (UInt32 channel = 1; channel <= s->rt.channels; channel++)
		WATCH(s->device, channel_output, OUTPUT, channel);
	for (size_t i = 0; i < s->stream_count; i++)
		WATCH(s->streams[i], stream_global, GLOBAL, MAIN);
#undef WATCH
	s->watched = add;
}

struct ca_stream *ca_open(AudioDeviceID id, const struct ca_config *cfg, struct ca_monitor *monitor,
                          int exclusive, const char **op, OSStatus *status, OSStatus *cleanup) {
	*op = "allocate a stream";
	*status = kAudio_MemFullError;
	*cleanup = noErr;
	struct ca_stream *s = calloc(1, sizeof(*s));
	if (!s)
		return NULL;
	s->device = id;
	s->monitor = monitor;
	s->source_rate = cfg->rate;
	s->streams = output_streams(id, &s->stream_count);
	s->rt = (struct flow_rt){.st = cfg->ring_state, .data = cfg->ring_data, .mask = cfg->ring_mask,
	                         .channels = cfg->channels, .src_bits = cfg->bits, .src_float = cfg->is_float};
	flow_rt_init(&s->rt);
	if (cfg->fade_in)
		flow_rt_fade_in(&s->rt);
	mach_timebase_info_data_t timebase;
	mach_timebase_info(&timebase);
	s->ticks_per_second = 1e9 * timebase.denom / timebase.numer;

	*status = exclusive ? open_exclusive(s, cfg, op) : open_shared(s, cfg, op);
	if (*status) {
		int quiesced;
		*cleanup = ca_close(s, &quiesced);
		return NULL;
	}
	watch_properties(s, true);
	return s;
}

OSStatus ca_start(struct ca_stream *s) {
	if (s->started)
		return noErr;
	__atomic_store_n(&s->end_tick, 0, __ATOMIC_RELAXED);
	OSStatus err = s->io ? AudioDeviceStart(s->device, s->io) : AudioOutputUnitStart(s->hal);
	if (!err) {
		s->started = true;
		s->stopped_delay = 0;
	}
	return err;
}

static uint64_t pending_frames(struct ca_stream *s) {
	uint64_t end = __atomic_load_n(&s->end_tick, __ATOMIC_RELAXED);
	uint64_t now = mach_absolute_time();
	return end > now ? (uint64_t)ceil((end - now) * s->source_rate / s->ticks_per_second) : 0;
}

OSStatus ca_stop(struct ca_stream *s) {
	if (!s->started)
		return noErr;
	OSStatus err = s->io ? AudioDeviceStop(s->device, s->io) : AudioOutputUnitStop(s->hal);
	if (!err) {
		s->stopped_delay = pending_frames(s);
		s->started = false;
		if (s->converter)
			err = AudioUnitReset(s->converter, kAudioUnitScope_Global, 0);
	}
	return err;
}

static void save_error(OSStatus *first, OSStatus err) {
	if (!*first)
		*first = err;
}

OSStatus ca_close(struct ca_stream *s, int *quiesced) {
	*quiesced = 1;
	OSStatus first = ca_stop(s);
	if (s->watched)
		watch_properties(s, false);
	if (s->io) {
		OSStatus err = AudioDeviceDestroyIOProcID(s->device, s->io);
		// An unplugged device can reject the destroy because the ID is gone.
		if (err != kAudioHardwareBadObjectError && err != kAudioHardwareBadDeviceError) {
			save_error(&first, err);
			if (err)
				*quiesced = 0;
		}
	}
	if (s->hal) {
		AudioUnitUninitialize(s->hal);
		OSStatus err = AudioComponentInstanceDispose(s->hal);
		save_error(&first, err);
		if (err)
			*quiesced = 0;
	}
	if (s->hog && hog_owner(s->device) == getpid()) {
		if (s->restore_rate)
			save_error(&first, set_rate(s->device, s->old_rate));
		if (s->restore_physical)
			save_error(&first, set_format(s->direct_stream, kAudioStreamPropertyPhysicalFormat, s->old_physical));
		if (s->restore_virtual)
			save_error(&first, set_format(s->direct_stream, kAudioStreamPropertyVirtualFormat, s->old_virtual));
		pid_t release = -1;
		save_error(&first, set(s->device, property(kAudioDevicePropertyHogMode, GLOBAL, MAIN), &release, sizeof(release)));
	}
	// Keep the callback's state alive if Core Audio did not detach it. The
	// device itself was given back above in any case.
	if (!*quiesced)
		return first;
	if (s->converter)
		save_error(&first, AudioComponentInstanceDispose(s->converter));
	free(s->scratch);
	free(s->streams);
	free(s);
	return first;
}

int ca_is_exclusive(const struct ca_stream *s) { return s->hog; }
void ca_gain(struct ca_stream *s, double gain) { flow_rt_set_gain(&s->rt, gain); }
int64_t ca_delay(struct ca_stream *s) { return s->started ? pending_frames(s) : s->stopped_delay; }

static int nonunity(AudioDeviceID id, UInt32 channel) {
	UInt32 mute = 0;
	Float32 volume = 1, decibels = 0;
	return (!get(id, property(kAudioDevicePropertyMute, OUTPUT, channel), &mute, sizeof(mute)) && mute) ||
	       (!get(id, property(kAudioDevicePropertyVolumeScalar, OUTPUT, channel), &volume, sizeof(volume)) && volume != 1.0f) ||
	       // The top of the slider amplifies on some devices.
	       (!get(id, property(kAudioDevicePropertyVolumeDecibels, OUTPUT, channel), &decibels, sizeof(decibels)) && decibels > 0.01f);
}

void ca_facts(struct ca_stream *s, struct ca_facts *f) {
	*f = (struct ca_facts){.encoding = s->rt.enc, .channels = s->rt.channels};
	f->alive = alive(s->device) && output_channels(s->device) != 0;
	if (!f->alive)
		return;

	Float64 nominal = ca_rate(s->device);
	f->graph_rate = s->io ? nominal : unit_format(s->hal, kAudioUnitScope_Output).mSampleRate;
	f->stale = (f->graph_rate > 0 && f->graph_rate != s->graph_rate) || (nominal > 0 && nominal != s->graph_rate);
	f->owned = s->hog && hog_owner(s->device) == getpid();
	f->volume = nonunity(s->device, MAIN);
	UInt32 device_latency = 0, max_stream_latency = 0;
	get(s->device, property(kAudioDevicePropertyLatency, OUTPUT, MAIN), &device_latency, sizeof(device_latency));

	size_t count;
	AudioStreamID *streams = output_streams(s->device, &count);
	for (size_t i = 0; i < count; i++) {
		AudioStreamBasicDescription physical = stream_format(streams[i], kAudioStreamPropertyPhysicalFormat);
		if (physical.mFormatID == kAudioFormatLinearPCM) {
			if (i == 0) {
				f->device_rate = physical.mSampleRate;
				f->physical_bits = physical.mBitsPerChannel;
			} else if (f->device_rate != physical.mSampleRate || f->physical_bits != physical.mBitsPerChannel) {
				f->heterogeneous = 1;
			}
		} else {
			f->heterogeneous = 1;
		}
		f->physical_channels += physical.mChannelsPerFrame;
		UInt32 latency = 0;
		get(streams[i], property(kAudioStreamPropertyLatency, GLOBAL, MAIN), &latency, sizeof(latency));
		if (latency > max_stream_latency)
			max_stream_latency = latency;
	}
	for (UInt32 channel = 1; channel <= f->physical_channels && !f->volume; channel++)
		f->volume = nonunity(s->device, channel);
	if (f->graph_rate > 0) {
		uint64_t latency = (uint64_t)((device_latency + (double)max_stream_latency) / f->graph_rate * s->ticks_per_second);
		__atomic_store_n(&s->hardware_latency, latency, __ATOMIC_RELAXED);
	}

	if (s->io && count == 1 && streams[0] == s->direct_stream) {
		AudioStreamBasicDescription physical = stream_format(s->direct_stream, kAudioStreamPropertyPhysicalFormat);
		AudioStreamBasicDescription virtual = stream_format(s->direct_stream, kAudioStreamPropertyVirtualFormat);
		f->direct_match = same_format(s->direct_format, virtual) && same_format(virtual, physical);
	}
	free(streams);
	if (f->heterogeneous) {
		f->physical_bits = 0;
		f->device_rate = 0;
	}
}
