// The PipeWire side of the Linux backend: one connection with a registry
// mirror (sinks, links, the default sink) and any number of playback
// streams. Everything runs on PipeWire's thread loop; the Go side calls in
// under the loop lock and is told about changes through a pipe, so that no
// Go code ever runs on a PipeWire thread.
//
// It uses nothing newer than PipeWire 1.0.
#ifndef FLOW_PW_H
#define FLOW_PW_H

#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>
#include <unistd.h>

#include <pipewire/extensions/metadata.h>
#include <pipewire/pipewire.h>
#include <spa/param/audio/format-utils.h>
#include <spa/param/props.h>
#include <spa/pod/iter.h>
#include <spa/utils/result.h>
#include <spa/utils/string.h>

#include "rt.h"

#define SW_MAX_NODES 64
#define SW_MAX_LINKS 1024
#define SW_MAX_RATES 24
#define SW_MAX_STREAMS 16

// What the pipe carries: one byte per event.
#define SW_NOTE_REGISTRY 'r' // a sink, a link or the default sink changed
#define SW_NOTE_STREAM 's'   // a stream changed state or format
#define SW_NOTE_GONE 'x'     // the connection to the daemon broke

// A sink as Go sees it.
struct sw_node_info {
	uint32_t id;
	char name[256];        // node.name: the device ID
	char description[256]; // node.description
	char media_class[64];
	char api[32];         // device.api: alsa, bluez5, ...
	char bus[32];         // device.bus: pci, usb, bluetooth
	char form_factor[32]; // device.form-factor
	char profile[128];    // device.profile.name
	char factory[64];     // factory.name
	int is_virtual;       // node.virtual
	int is_network;       // node.network
	int has_device;       // device.id is set: a node of a hardware device
	int state;            // enum pw_node_state
	uint32_t rates[SW_MAX_RATES];
	uint32_t n_rates;
	uint32_t rate_min, rate_max; // when the device takes a range of rates
	uint32_t max_bits;           // widest integer format it offers, 0 = unknown
	uint32_t cur_rate, cur_channels, cur_bits; // negotiated format, 0 = none
	int cur_float;
	int soft_known;      // Props were seen
	float soft_min;      // smallest software volume over the channels
	float soft_max;
	int soft_mute;
};

struct sw_conn;

struct sw_node {
	struct sw_node_info info;
	struct sw_conn *conn;
	struct pw_proxy *proxy;
	struct spa_hook listener;
	int enum_fresh; // the next EnumFormat param starts a new list
};

struct sw_link {
	uint32_t id, out_node, in_node;
};

struct sw_stream {
	struct sw_conn *conn;
	struct pw_stream *stream;
	struct spa_hook listener;
	struct flow_rt rt;
	struct spa_io_position *position; // valid inside process only
	uint32_t rate, stride;
	// written on the realtime thread, read anywhere
	uint32_t graph_rate;
	uint32_t quantum;
	uint32_t driver_id;
	// written on the loop thread, read under the loop lock
	int state;
	char error[256];
	int have_format;
	int started;           // set by the first Start: silence before it
	uint32_t neg_rate, neg_channels, neg_format;
};

struct sw_conn {
	struct pw_thread_loop *loop;
	struct pw_context *context;
	struct pw_core *core;
	struct pw_registry *registry;
	struct spa_hook core_listener;
	struct spa_hook registry_listener;
	struct pw_proxy *metadata;
	struct spa_hook metadata_listener;
	uint32_t metadata_id;
	char default_sink[256];
	struct sw_node nodes[SW_MAX_NODES];
	struct sw_link links[SW_MAX_LINKS];
	int n_links;
	int notify_fd;
	int gone;
	int pending_seq, done_seq;
};

static void sw_note(struct sw_conn *c, char what) {
	// The pipe is non-blocking: when it is full the reader has plenty to
	// wake up for already.
	ssize_t n = write(c->notify_fd, &what, 1);
	(void)n;
}

static void sw_copy(char *dst, size_t size, const char *src) {
	snprintf(dst, size, "%s", src ? src : "");
}

// ---- nodes ----

static struct sw_node *sw_find_node(struct sw_conn *c, uint32_t id) {
	int i;
	for (i = 0; i < SW_MAX_NODES; i++)
		if (c->nodes[i].proxy && c->nodes[i].info.id == id)
			return &c->nodes[i];
	return NULL;
}

static uint32_t sw_format_bits(uint32_t format, int *is_float) {
	*is_float = 0;
	switch (format) {
	case SPA_AUDIO_FORMAT_S8:
	case SPA_AUDIO_FORMAT_U8:
		return 8;
	case SPA_AUDIO_FORMAT_S16_LE:
	case SPA_AUDIO_FORMAT_S16_BE:
	case SPA_AUDIO_FORMAT_U16_LE:
	case SPA_AUDIO_FORMAT_U16_BE:
		return 16;
	case SPA_AUDIO_FORMAT_S24_LE:
	case SPA_AUDIO_FORMAT_S24_BE:
	case SPA_AUDIO_FORMAT_S24_32_LE:
	case SPA_AUDIO_FORMAT_S24_32_BE:
	case SPA_AUDIO_FORMAT_U24_LE:
	case SPA_AUDIO_FORMAT_U24_BE:
	case SPA_AUDIO_FORMAT_U24_32_LE:
	case SPA_AUDIO_FORMAT_U24_32_BE:
		return 24;
	case SPA_AUDIO_FORMAT_S32_LE:
	case SPA_AUDIO_FORMAT_S32_BE:
	case SPA_AUDIO_FORMAT_U32_LE:
	case SPA_AUDIO_FORMAT_U32_BE:
		return 32;
	case SPA_AUDIO_FORMAT_F32_LE:
	case SPA_AUDIO_FORMAT_F32_BE:
	case SPA_AUDIO_FORMAT_F32P:
		*is_float = 1;
		return 32;
	case SPA_AUDIO_FORMAT_F64_LE:
	case SPA_AUDIO_FORMAT_F64_BE:
		*is_float = 1;
		return 64;
	}
	return 0;
}

static void sw_add_rate(struct sw_node_info *n, uint32_t rate) {
	uint32_t i;
	for (i = 0; i < n->n_rates; i++)
		if (n->rates[i] == rate)
			return;
	if (rate && n->n_rates < SW_MAX_RATES)
		n->rates[n->n_rates++] = rate;
}

// One EnumFormat entry of a sink: collect the rates and the widest format.
static void sw_node_enum_format(struct sw_node *node, const struct spa_pod *param) {
	struct sw_node_info *n = &node->info;
	uint32_t mtype, msub;
	const struct spa_pod_prop *prop;
	if (spa_format_parse(param, &mtype, &msub) < 0 || mtype != SPA_MEDIA_TYPE_audio || msub != SPA_MEDIA_SUBTYPE_raw)
		return;
	SPA_POD_OBJECT_FOREACH((const struct spa_pod_object *)param, prop) {
		uint32_t n_vals, choice, i;
		const struct spa_pod *vals = spa_pod_get_values(&prop->value, &n_vals, &choice);
		const uint32_t *v;
		if (vals == NULL || n_vals == 0)
			continue;
		v = SPA_POD_BODY_CONST(vals);
		if (prop->key == SPA_FORMAT_AUDIO_rate && vals->type == SPA_TYPE_Int) {
			if ((choice == SPA_CHOICE_Range || choice == SPA_CHOICE_Step) && n_vals >= 3) {
				if (n->rate_min == 0 || v[1] < n->rate_min)
					n->rate_min = v[1];
				if (v[2] > n->rate_max)
					n->rate_max = v[2];
			} else {
				// None: one value. Enum: the default, then every choice.
				for (i = (choice == SPA_CHOICE_Enum && n_vals > 1) ? 1 : 0; i < n_vals; i++)
					sw_add_rate(n, v[i]);
			}
		} else if (prop->key == SPA_FORMAT_AUDIO_format && vals->type == SPA_TYPE_Id) {
			for (i = 0; i < n_vals; i++) {
				int is_float;
				uint32_t bits = sw_format_bits(v[i], &is_float);
				if (!is_float && bits > n->max_bits)
					n->max_bits = bits;
			}
		}
	}
}

static void sw_node_props(struct sw_node_info *n, const struct spa_pod *param) {
	const struct spa_pod_prop *prop;
	if (!spa_pod_is_object(param))
		return;
	SPA_POD_OBJECT_FOREACH((const struct spa_pod_object *)param, prop) {
		if (prop->key == SPA_PROP_softVolumes) {
			float vols[64];
			uint32_t i, count = spa_pod_copy_array(&prop->value, SPA_TYPE_Float, vols, 64);
			if (count > 0) {
				n->soft_known = 1;
				n->soft_min = n->soft_max = vols[0];
				for (i = 1; i < count; i++) {
					if (vols[i] < n->soft_min)
						n->soft_min = vols[i];
					if (vols[i] > n->soft_max)
						n->soft_max = vols[i];
				}
			}
		} else if (prop->key == SPA_PROP_softMute) {
			bool b = false;
			if (spa_pod_get_bool(&prop->value, &b) == 0)
				n->soft_mute = b;
		}
	}
}

static void sw_on_node_info(void *data, const struct pw_node_info *info) {
	struct sw_node *node = data;
	struct sw_node_info *n = &node->info;
	n->state = info->state;
	if (info->state != PW_NODE_STATE_RUNNING && info->state != PW_NODE_STATE_IDLE)
		n->cur_rate = n->cur_channels = n->cur_bits = 0; // a suspended device has no format
	// Other changes arrive with an empty, non-NULL dictionary.
	if ((info->change_mask & PW_NODE_CHANGE_MASK_PROPS) && info->props) {
		const char *s;
		sw_copy(n->description, sizeof n->description, spa_dict_lookup(info->props, PW_KEY_NODE_DESCRIPTION));
		if (n->description[0] == 0)
			sw_copy(n->description, sizeof n->description, spa_dict_lookup(info->props, PW_KEY_NODE_NICK));
		sw_copy(n->api, sizeof n->api, spa_dict_lookup(info->props, PW_KEY_DEVICE_API));
		sw_copy(n->bus, sizeof n->bus, spa_dict_lookup(info->props, PW_KEY_DEVICE_BUS));
		sw_copy(n->form_factor, sizeof n->form_factor, spa_dict_lookup(info->props, PW_KEY_DEVICE_FORM_FACTOR));
		sw_copy(n->profile, sizeof n->profile, spa_dict_lookup(info->props, "device.profile.name"));
		sw_copy(n->factory, sizeof n->factory, spa_dict_lookup(info->props, PW_KEY_FACTORY_NAME));
		n->is_virtual = (s = spa_dict_lookup(info->props, PW_KEY_NODE_VIRTUAL)) && spa_atob(s);
		n->is_network = (s = spa_dict_lookup(info->props, "node.network")) && spa_atob(s);
		n->has_device = spa_dict_lookup(info->props, PW_KEY_DEVICE_ID) != NULL;
	}
	sw_note(node->conn, SW_NOTE_REGISTRY);
}

static void sw_on_node_param(void *data, int seq, uint32_t id, uint32_t index, uint32_t next, const struct spa_pod *param) {
	struct sw_node *node = data;
	struct sw_node_info *n = &node->info;
	(void)seq;
	(void)next;
	if (param == NULL)
		return;
	switch (id) {
	case SPA_PARAM_EnumFormat:
		if (index == 0) {
			n->n_rates = n->rate_min = n->rate_max = n->max_bits = 0;
		}
		sw_node_enum_format(node, param);
		break;
	case SPA_PARAM_Format: {
		struct spa_audio_info_raw raw;
		uint32_t mtype, msub;
		if (spa_format_parse(param, &mtype, &msub) >= 0 && mtype == SPA_MEDIA_TYPE_audio &&
		    msub == SPA_MEDIA_SUBTYPE_raw && spa_format_audio_raw_parse(param, &raw) >= 0) {
			n->cur_rate = raw.rate;
			n->cur_channels = raw.channels;
			n->cur_bits = sw_format_bits(raw.format, &n->cur_float);
		}
		break;
	}
	case SPA_PARAM_Props:
		sw_node_props(n, param);
		break;
	}
	sw_note(node->conn, SW_NOTE_REGISTRY);
}

static const struct pw_node_events sw_node_events = {
	PW_VERSION_NODE_EVENTS,
	.info = sw_on_node_info,
	.param = sw_on_node_param,
};

// ---- the default sink (metadata) ----

static int sw_on_metadata(void *data, uint32_t subject, const char *key, const char *type, const char *value) {
	struct sw_conn *c = data;
	(void)subject;
	(void)type;
	if (key && spa_streq(key, "default.audio.sink")) {
		// The value is {"name":"<node.name>"}.
		const char *p = value ? strstr(value, "\"name\"") : NULL;
		c->default_sink[0] = 0;
		if (p && (p = strchr(p + 6, ':')) && (p = strchr(p, '"'))) {
			size_t i = 0;
			for (p++; *p && *p != '"' && i + 1 < sizeof c->default_sink; p++) {
				if (*p == '\\' && p[1])
					p++;
				c->default_sink[i++] = *p;
			}
			c->default_sink[i] = 0;
		}
		sw_note(c, SW_NOTE_REGISTRY);
	}
	return 0;
}

static const struct pw_metadata_events sw_metadata_events = {
	PW_VERSION_METADATA_EVENTS,
	.property = sw_on_metadata,
};

// ---- registry ----

static void sw_on_global(void *data, uint32_t id, uint32_t permissions, const char *type, uint32_t version,
                         const struct spa_dict *props) {
	struct sw_conn *c = data;
	(void)permissions;
	(void)version;
	if (props == NULL)
		return;
	if (spa_streq(type, PW_TYPE_INTERFACE_Node)) {
		const char *mc = spa_dict_lookup(props, PW_KEY_MEDIA_CLASS);
		int i;
		if (mc == NULL || (!spa_streq(mc, "Audio/Sink") && !spa_streq(mc, "Audio/Duplex")))
			return;
		for (i = 0; i < SW_MAX_NODES; i++) {
			struct sw_node *node = &c->nodes[i];
			static const uint32_t ids[] = {SPA_PARAM_EnumFormat, SPA_PARAM_Format, SPA_PARAM_Props};
			if (node->proxy)
				continue;
			memset(node, 0, sizeof *node);
			node->conn = c;
			node->info.id = id;
			sw_copy(node->info.name, sizeof node->info.name, spa_dict_lookup(props, PW_KEY_NODE_NAME));
			sw_copy(node->info.description, sizeof node->info.description, spa_dict_lookup(props, PW_KEY_NODE_DESCRIPTION));
			sw_copy(node->info.media_class, sizeof node->info.media_class, mc);
			node->proxy = pw_registry_bind(c->registry, id, type, PW_VERSION_NODE, 0);
			if (node->proxy == NULL)
				return;
			pw_proxy_add_object_listener(node->proxy, &node->listener, &sw_node_events, node);
			pw_node_subscribe_params((struct pw_node *)node->proxy, (uint32_t *)ids, 3);
			break;
		}
	} else if (spa_streq(type, PW_TYPE_INTERFACE_Link)) {
		const char *out = spa_dict_lookup(props, PW_KEY_LINK_OUTPUT_NODE);
		const char *in = spa_dict_lookup(props, PW_KEY_LINK_INPUT_NODE);
		if (out && in && c->n_links < SW_MAX_LINKS) {
			struct sw_link *l = &c->links[c->n_links++];
			l->id = id;
			l->out_node = (uint32_t)atoi(out);
			l->in_node = (uint32_t)atoi(in);
		}
	} else if (spa_streq(type, PW_TYPE_INTERFACE_Metadata)) {
		const char *name = spa_dict_lookup(props, PW_KEY_METADATA_NAME);
		if (name && spa_streq(name, "default") && c->metadata == NULL) {
			c->metadata = pw_registry_bind(c->registry, id, type, PW_VERSION_METADATA, 0);
			if (c->metadata) {
				c->metadata_id = id;
				pw_proxy_add_object_listener(c->metadata, &c->metadata_listener, &sw_metadata_events, c);
			}
		}
		return;
	} else {
		return;
	}
	sw_note(c, SW_NOTE_REGISTRY);
}

static void sw_on_global_remove(void *data, uint32_t id) {
	struct sw_conn *c = data;
	struct sw_node *node = sw_find_node(c, id);
	int i;
	if (node) {
		spa_hook_remove(&node->listener);
		pw_proxy_destroy(node->proxy);
		node->proxy = NULL;
		sw_note(c, SW_NOTE_REGISTRY);
		return;
	}
	if (c->metadata && c->metadata_id == id) {
		spa_hook_remove(&c->metadata_listener);
		pw_proxy_destroy(c->metadata);
		c->metadata = NULL;
		return;
	}
	for (i = 0; i < c->n_links; i++) {
		if (c->links[i].id == id) {
			c->links[i] = c->links[--c->n_links];
			sw_note(c, SW_NOTE_REGISTRY);
			return;
		}
	}
}

static const struct pw_registry_events sw_registry_events = {
	PW_VERSION_REGISTRY_EVENTS,
	.global = sw_on_global,
	.global_remove = sw_on_global_remove,
};

// ---- core ----

static void sw_on_core_done(void *data, uint32_t id, int seq) {
	struct sw_conn *c = data;
	if (id == PW_ID_CORE) {
		c->done_seq = seq;
		pw_thread_loop_signal(c->loop, false);
	}
}

static void sw_on_core_error(void *data, uint32_t id, int seq, int res, const char *message) {
	struct sw_conn *c = data;
	(void)seq;
	(void)message;
	if (id == PW_ID_CORE && res == -EPIPE) {
		c->gone = 1;
		sw_note(c, SW_NOTE_GONE);
		pw_thread_loop_signal(c->loop, false);
	}
}

static const struct pw_core_events sw_core_events = {
	PW_VERSION_CORE_EVENTS,
	.done = sw_on_core_done,
	.error = sw_on_core_error,
};

// Waits until the daemon has answered everything sent so far. The loop
// lock must be held.
static int sw_roundtrip(struct sw_conn *c) {
	c->pending_seq = pw_core_sync(c->core, PW_ID_CORE, c->pending_seq);
	while (c->done_seq != c->pending_seq && !c->gone)
		if (pw_thread_loop_timed_wait(c->loop, 3) != 0)
			return -ETIMEDOUT;
	return c->gone ? -EPIPE : 0;
}

static void sw_disconnect(struct sw_conn *c) {
	int i;
	if (c == NULL)
		return;
	if (c->loop)
		pw_thread_loop_stop(c->loop);
	for (i = 0; i < SW_MAX_NODES; i++)
		if (c->nodes[i].proxy) {
			spa_hook_remove(&c->nodes[i].listener);
			pw_proxy_destroy(c->nodes[i].proxy);
		}
	if (c->metadata) {
		spa_hook_remove(&c->metadata_listener);
		pw_proxy_destroy(c->metadata);
	}
	if (c->registry)
		pw_proxy_destroy((struct pw_proxy *)c->registry);
	if (c->core)
		pw_core_disconnect(c->core);
	if (c->context)
		pw_context_destroy(c->context);
	if (c->loop)
		pw_thread_loop_destroy(c->loop);
	free(c);
}

// Connects to the PipeWire daemon and loads the list of sinks. notify_fd is
// the write end of a non-blocking pipe.
static struct sw_conn *sw_connect(int notify_fd, char *err, size_t errlen) {
	struct sw_conn *c;
	pw_init(NULL, NULL);
	c = calloc(1, sizeof *c);
	if (c == NULL) {
		snprintf(err, errlen, "out of memory");
		return NULL;
	}
	c->notify_fd = notify_fd;
	c->loop = pw_thread_loop_new("flow-audio", NULL);
	if (c->loop)
		c->context = pw_context_new(pw_thread_loop_get_loop(c->loop),
		                            pw_properties_new(PW_KEY_APP_NAME, "Flow", PW_KEY_APP_ICON_NAME, "flow",
		                                              PW_KEY_APP_ID, "dev.azvya.flow", NULL),
		                            0);
	if (c->context == NULL || pw_thread_loop_start(c->loop) < 0) {
		snprintf(err, errlen, "cannot start the PipeWire client: %s", strerror(errno));
		sw_disconnect(c);
		return NULL;
	}
	pw_thread_loop_lock(c->loop);
	c->core = pw_context_connect(c->context, NULL, 0);
	if (c->core == NULL) {
		snprintf(err, errlen, "cannot connect to the PipeWire daemon: %s", strerror(errno));
		pw_thread_loop_unlock(c->loop);
		sw_disconnect(c);
		return NULL;
	}
	pw_core_add_listener(c->core, &c->core_listener, &sw_core_events, c);
	c->registry = pw_core_get_registry(c->core, PW_VERSION_REGISTRY, 0);
	pw_registry_add_listener(c->registry, &c->registry_listener, &sw_registry_events, c);
	// First round: the globals. Second: the properties and formats of the
	// sinks that were bound in the first.
	if (sw_roundtrip(c) < 0 || sw_roundtrip(c) < 0) {
		snprintf(err, errlen, "the PipeWire daemon does not answer");
		pw_thread_loop_unlock(c->loop);
		sw_disconnect(c);
		return NULL;
	}
	pw_thread_loop_unlock(c->loop);
	return c;
}

// Copies the sinks into out and returns how many there are.
static int sw_snapshot(struct sw_conn *c, struct sw_node_info *out, int max, char *default_sink, size_t len) {
	int i, n = 0;
	pw_thread_loop_lock(c->loop);
	for (i = 0; i < SW_MAX_NODES && n < max; i++)
		if (c->nodes[i].proxy)
			out[n++] = c->nodes[i].info;
	snprintf(default_sink, len, "%s", c->default_sink);
	pw_thread_loop_unlock(c->loop);
	return n;
}

// ---- streams ----

static void sw_on_stream_state(void *data, enum pw_stream_state old, enum pw_stream_state state, const char *error) {
	struct sw_stream *s = data;
	(void)old;
	s->state = state;
	if (error)
		sw_copy(s->error, sizeof s->error, error);
	sw_note(s->conn, SW_NOTE_STREAM);
	pw_thread_loop_signal(s->conn->loop, false);
}

static void sw_on_stream_param(void *data, uint32_t id, const struct spa_pod *param) {
	struct sw_stream *s = data;
	struct spa_audio_info_raw raw;
	if (id != SPA_PARAM_Format || param == NULL)
		return;
	if (spa_format_audio_raw_parse(param, &raw) >= 0) {
		s->neg_rate = raw.rate;
		s->neg_channels = raw.channels;
		s->neg_format = raw.format;
		s->have_format = 1;
		sw_note(s->conn, SW_NOTE_STREAM);
		pw_thread_loop_signal(s->conn->loop, false);
	}
}

static void sw_on_stream_io(void *data, uint32_t id, void *area, uint32_t size) {
	struct sw_stream *s = data;
	(void)size;
	if (id == SPA_IO_Position)
		s->position = area;
}

// The device callback. It runs on PipeWire's realtime thread.
static void sw_on_process(void *data) {
	struct sw_stream *s = data;
	struct pw_buffer *b = pw_stream_dequeue_buffer(s->stream);
	struct spa_data *d;
	uint32_t frames;
	if (b == NULL)
		return;
	d = &b->buffer->datas[0];
	if (d->data == NULL) {
		pw_stream_queue_buffer(s->stream, b);
		return;
	}
	frames = d->maxsize / s->stride;
	if (b->requested && b->requested < frames)
		frames = (uint32_t)b->requested;
	if (__atomic_load_n(&s->started, __ATOMIC_ACQUIRE))
		flow_rt_render(&s->rt, d->data, frames);
	else
		memset(d->data, 0, (size_t)frames * s->stride);
	d->chunk->offset = 0;
	d->chunk->stride = (int32_t)s->stride;
	d->chunk->size = frames * s->stride;
	pw_stream_queue_buffer(s->stream, b);
	if (s->position) {
		__atomic_store_n(&s->graph_rate, s->position->clock.rate.denom, __ATOMIC_RELAXED);
		__atomic_store_n(&s->quantum, (uint32_t)s->position->clock.duration, __ATOMIC_RELAXED);
		__atomic_store_n(&s->driver_id, s->position->clock.id, __ATOMIC_RELAXED);
	}
}

static const struct pw_stream_events sw_stream_events = {
	PW_VERSION_STREAM_EVENTS,
	.state_changed = sw_on_stream_state,
	.param_changed = sw_on_stream_param,
	.io_changed = sw_on_stream_io,
	.process = sw_on_process,
};

struct sw_stream_config {
	const char *target;     // node.name of the sink, NULL = default
	const char *media_name;
	uint32_t rate, channels;
	uint32_t src_bits, src_float;
	uint32_t enc;           // FLOW_S16 ...
	uint32_t exact;
	int exclusive;
	int fade_in;            // the first block rises from silence
	uint32_t period;        // frames per cycle to ask for
	int no_resample;        // set resample.disable on the stream
	struct flow_ring_state *ring_state;
	int32_t *ring_data;
	uint64_t ring_mask;
};

// Standard channel orders, as FLAC and WAV use them.
static void sw_positions(uint32_t channels, uint32_t *pos) {
	static const uint32_t layouts[8][8] = {
		{SPA_AUDIO_CHANNEL_MONO},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR, SPA_AUDIO_CHANNEL_FC},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR, SPA_AUDIO_CHANNEL_RL, SPA_AUDIO_CHANNEL_RR},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR, SPA_AUDIO_CHANNEL_FC, SPA_AUDIO_CHANNEL_RL, SPA_AUDIO_CHANNEL_RR},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR, SPA_AUDIO_CHANNEL_FC, SPA_AUDIO_CHANNEL_LFE, SPA_AUDIO_CHANNEL_RL,
		 SPA_AUDIO_CHANNEL_RR},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR, SPA_AUDIO_CHANNEL_FC, SPA_AUDIO_CHANNEL_LFE, SPA_AUDIO_CHANNEL_RC,
		 SPA_AUDIO_CHANNEL_SL, SPA_AUDIO_CHANNEL_SR},
		{SPA_AUDIO_CHANNEL_FL, SPA_AUDIO_CHANNEL_FR, SPA_AUDIO_CHANNEL_FC, SPA_AUDIO_CHANNEL_LFE, SPA_AUDIO_CHANNEL_RL,
		 SPA_AUDIO_CHANNEL_RR, SPA_AUDIO_CHANNEL_SL, SPA_AUDIO_CHANNEL_SR},
	};
	uint32_t i;
	for (i = 0; i < channels && i < 8; i++)
		pos[i] = layouts[channels - 1][i];
}

// Creates a stream and starts connecting it. The caller waits for it with
// sw_stream_wait. It connects active and plays silence, because PipeWire
// never negotiates a format for an inactive node; sw_stream_wait then
// deactivates it until the player starts it.
static struct sw_stream *sw_stream_open(struct sw_conn *c, const struct sw_stream_config *cfg, char *err, size_t errlen) {
	struct sw_stream *s = calloc(1, sizeof *s);
	struct pw_properties *props;
	struct spa_audio_info_raw raw;
	uint8_t buffer[1024];
	struct spa_pod_builder b = SPA_POD_BUILDER_INIT(buffer, sizeof buffer);
	const struct spa_pod *params[1];
	enum pw_stream_flags flags = PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_MAP_BUFFERS | PW_STREAM_FLAG_RT_PROCESS;
	int res;
	if (s == NULL) {
		snprintf(err, errlen, "out of memory");
		return NULL;
	}
	s->conn = c;
	s->rate = cfg->rate;
	s->stride = flow_enc_bytes(cfg->enc) * cfg->channels;
	s->rt.st = cfg->ring_state;
	s->rt.data = cfg->ring_data;
	s->rt.mask = cfg->ring_mask;
	s->rt.channels = cfg->channels;
	s->rt.src_bits = cfg->src_bits;
	s->rt.src_float = cfg->src_float;
	s->rt.enc = cfg->enc;
	s->rt.exact = cfg->exact;
	flow_rt_init(&s->rt);
	if (cfg->fade_in)
		flow_rt_fade_in(&s->rt);

	props = pw_properties_new(PW_KEY_MEDIA_TYPE, "Audio", PW_KEY_MEDIA_CATEGORY, "Playback", PW_KEY_MEDIA_ROLE, "Music",
	                          PW_KEY_NODE_NAME, "flow", PW_KEY_NODE_DESCRIPTION, "Flow", PW_KEY_MEDIA_NAME,
	                          cfg->media_name && cfg->media_name[0] ? cfg->media_name : "Flow", NULL);
	// Ask the graph to run at the file's rate. It does so only when the rate
	// is among clock.allowed-rates and the device is not busy at another one.
	pw_properties_setf(props, PW_KEY_NODE_RATE, "1/%u", cfg->rate);
	pw_properties_setf(props, PW_KEY_NODE_LATENCY, "%u/%u", cfg->period, cfg->rate);
	if (cfg->target && cfg->target[0]) {
		pw_properties_set(props, PW_KEY_TARGET_OBJECT, cfg->target);
		// A chosen device that goes away must not be replaced behind the
		// user's back by the speakers.
		pw_properties_set(props, PW_KEY_NODE_DONT_RECONNECT, "true");
	}
	if (cfg->exclusive) {
		// Sole access: the session manager links nobody else to the sink
		// while this stream is linked, and refuses the link when somebody
		// already is.
		flags |= PW_STREAM_FLAG_EXCLUSIVE;
		// The sink's driver runs at the file's rate for as long as this
		// stream is active, whatever clock.allowed-rates says.
		pw_properties_setf(props, PW_KEY_NODE_FORCE_RATE, "%u", cfg->rate);
	}
	if (cfg->no_resample)
		pw_properties_set(props, "resample.disable", "true");

	s->stream = pw_stream_new(c->core, "flow", props);
	if (s->stream == NULL) {
		snprintf(err, errlen, "cannot create a PipeWire stream: %s", strerror(errno));
		free(s);
		return NULL;
	}
	pw_stream_add_listener(s->stream, &s->listener, &sw_stream_events, s);

	spa_zero(raw);
	raw.format = cfg->enc == FLOW_S16   ? SPA_AUDIO_FORMAT_S16_LE
	             : cfg->enc == FLOW_S24 ? SPA_AUDIO_FORMAT_S24_LE
	             : cfg->enc == FLOW_S32 ? SPA_AUDIO_FORMAT_S32_LE
	                                     : SPA_AUDIO_FORMAT_F32_LE;
	raw.rate = cfg->rate;
	raw.channels = cfg->channels;
	if (cfg->channels <= 8)
		sw_positions(cfg->channels, raw.position);
	else
		raw.flags = SPA_AUDIO_FLAG_UNPOSITIONED;
	params[0] = spa_format_audio_raw_build(&b, SPA_PARAM_EnumFormat, &raw);

	res = pw_stream_connect(s->stream, PW_DIRECTION_OUTPUT, PW_ID_ANY, flags, params, 1);
	if (res < 0) {
		snprintf(err, errlen, "cannot connect the PipeWire stream: %s", spa_strerror(res));
		spa_hook_remove(&s->listener);
		pw_stream_destroy(s->stream);
		free(s);
		return NULL;
	}
	return s;
}

// Waits until the stream is linked and has a format (returns 0), failed
// (-1, with the reason in s->error) or the time is up (-2). The loop lock
// must be held.
static int sw_stream_wait(struct sw_stream *s, int seconds) {
	struct timespec end;
	clock_gettime(CLOCK_MONOTONIC, &end);
	end.tv_sec += seconds;
	for (;;) {
		struct timespec now;
		if (s->state == PW_STREAM_STATE_ERROR || s->state == PW_STREAM_STATE_UNCONNECTED || s->conn->gone)
			return -1;
		if (s->have_format && (s->state == PW_STREAM_STATE_PAUSED || s->state == PW_STREAM_STATE_STREAMING)) {
			pw_stream_set_active(s->stream, false);
			return 0;
		}
		clock_gettime(CLOCK_MONOTONIC, &now);
		if (now.tv_sec > end.tv_sec || (now.tv_sec == end.tv_sec && now.tv_nsec >= end.tv_nsec))
			return -2;
		pw_thread_loop_timed_wait(s->conn->loop, 1);
	}
}

static void sw_stream_close(struct sw_stream *s) {
	// Destroying the stream ends the realtime callback before it returns.
	spa_hook_remove(&s->listener);
	pw_stream_destroy(s->stream);
	free(s);
}

// Frames the device has taken from the ring but not played yet: the delay
// PipeWire reports for the cycle, less the time that passed since the cycle
// began. The loop lock must be held.
static int64_t sw_stream_delay(struct sw_stream *s) {
	struct pw_time t;
	struct timespec ts;
	double frames = 0;
	int64_t now;
	spa_zero(t);
	if (pw_stream_get_time_n(s->stream, &t, sizeof t) < 0 || t.rate.denom == 0)
		return 0;
	frames = (double)t.delay * t.rate.num / t.rate.denom * s->rate;
	frames += (double)t.buffered + (double)(t.queued / s->stride);
	clock_gettime(CLOCK_MONOTONIC, &ts);
	now = (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
	if (now > t.now)
		frames -= (double)(now - t.now) * 1e-9 * s->rate;
	return frames > 0 ? (int64_t)frames : 0;
}

// Everything Go wants to know about a stream in one call.
struct sw_facts {
	int state;
	int gone;
	char error[256];
	uint32_t node_id;
	uint32_t graph_rate, quantum, driver_id;
	uint32_t neg_rate, neg_channels, neg_format;
	int have_format;
	uint32_t links;        // links from this stream
	uint32_t other_links;  // links into the same sink from other nodes
	int have_sink;
	struct sw_node_info sink;
	uint32_t dithered;
};

static void sw_stream_facts(struct sw_stream *s, struct sw_facts *f) {
	struct sw_conn *c = s->conn;
	struct sw_node *sink = NULL;
	uint32_t sink_id = 0;
	int i;
	memset(f, 0, sizeof *f);
	pw_thread_loop_lock(c->loop);
	f->state = s->state;
	f->gone = c->gone;
	memcpy(f->error, s->error, sizeof f->error);
	f->node_id = pw_stream_get_node_id(s->stream);
	f->graph_rate = __atomic_load_n(&s->graph_rate, __ATOMIC_RELAXED);
	f->quantum = __atomic_load_n(&s->quantum, __ATOMIC_RELAXED);
	f->driver_id = __atomic_load_n(&s->driver_id, __ATOMIC_RELAXED);
	f->dithered = __atomic_load_n(&s->rt.dithered, __ATOMIC_RELAXED);
	f->neg_rate = s->neg_rate;
	f->neg_channels = s->neg_channels;
	f->neg_format = s->neg_format;
	f->have_format = s->have_format;
	for (i = 0; i < c->n_links; i++) {
		if (c->links[i].out_node == f->node_id) {
			f->links++;
			sink_id = c->links[i].in_node;
		}
	}
	if (sink_id) {
		for (i = 0; i < c->n_links; i++)
			if (c->links[i].in_node == sink_id && c->links[i].out_node != f->node_id)
				f->other_links++;
		sink = sw_find_node(c, sink_id);
	}
	if (sink) {
		f->have_sink = 1;
		f->sink = sink->info;
	}
	pw_thread_loop_unlock(c->loop);
}

// Frames one cycle takes from the ring, 0 before the first cycle.
static uint32_t sw_stream_quantum(struct sw_stream *s) {
	uint64_t quantum = __atomic_load_n(&s->quantum, __ATOMIC_RELAXED);
	uint32_t rate = __atomic_load_n(&s->graph_rate, __ATOMIC_RELAXED);
	return rate ? (uint32_t)((quantum * s->rate + rate - 1) / rate) : 0;
}

static int sw_stream_set_active(struct sw_stream *s, int active) {
	int res;
	pw_thread_loop_lock(s->conn->loop);
	if (active)
		__atomic_store_n(&s->started, 1, __ATOMIC_RELEASE);
	res = pw_stream_set_active(s->stream, active);
	pw_thread_loop_unlock(s->conn->loop);
	return res;
}

#endif
