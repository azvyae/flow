#ifndef FLOW_COREAUDIO_DARWIN_H
#define FLOW_COREAUDIO_DARWIN_H

#include <CoreAudio/CoreAudio.h>
#include "rt.h"

struct ca_monitor;
struct ca_stream;

struct ca_config {
	uint32_t rate, channels, bits, is_float;
	uint32_t processed; // integer formats of 24 bits or more will do too
	uint32_t fade_in;
	struct flow_ring_state *ring_state;
	int32_t *ring_data;
	uint64_t ring_mask;
};

struct ca_facts {
	double graph_rate, device_rate;
	uint32_t physical_bits, physical_channels, channels, encoding;
	int alive, owned, direct_match, volume, heterogeneous, stale;
};

OSStatus ca_devices(AudioDeviceID **ids, size_t *count);
AudioDeviceID ca_default(void);
char *ca_uid(AudioDeviceID id);
char *ca_name(AudioDeviceID id);
const char *ca_kind(AudioDeviceID id);
int ca_is_output(AudioDeviceID id);
double ca_rate(AudioDeviceID id);
AudioValueRange *ca_rates(AudioDeviceID id, size_t *count);
uint32_t ca_max_bits(AudioDeviceID id);

struct ca_monitor *ca_monitor_open(int fd, OSStatus *status);
void ca_monitor_close(struct ca_monitor *monitor);

struct ca_stream *ca_open(AudioDeviceID id, const struct ca_config *cfg, struct ca_monitor *monitor,
                          int exclusive, const char **operation, OSStatus *status, OSStatus *cleanup);
OSStatus ca_start(struct ca_stream *s);
OSStatus ca_stop(struct ca_stream *s);
OSStatus ca_close(struct ca_stream *s, int *quiesced);
int ca_is_exclusive(const struct ca_stream *s);
void ca_gain(struct ca_stream *s, double gain);
int64_t ca_delay(struct ca_stream *s);
void ca_facts(struct ca_stream *s, struct ca_facts *facts);

#endif
