// The PipeWire side of EqualizerSink: a connection of its own with a sink
// that other programs play into and a stream that plays on what the
// equalizer made of it, and a mirror of the streams, clients and stream
// targets of the graph.
//
// The two streams work like those of PipeWire's filter-chain module. That
// module itself is not used because its filters forget their past whenever a
// control changes, which clicks.
//
// Everything runs on the thread loop. The Go side calls in under the loop
// lock and learns about changes through a pipe.
#ifndef FLOW_EQSINK_H
#define FLOW_EQSINK_H

#include "pw.h"

#include "eqdsp.h"

#define EQ_MAX_STREAMS 128
#define EQ_MAX_CLIENTS 256

struct eq_sink;

struct eq_stream {
	uint32_t id; // 0 = free
	uint32_t client;
	char target[256]; // "target.object" of the default metadata, "" = none
	char type[32];
};

struct eq_client {
	struct eq_sink *sink;
	struct pw_proxy *proxy; // NULL = free
	struct spa_hook listener;
	uint32_t id;
	int sec_pid; // the process at the other end of the socket
	int app_pid; // the process it speaks for, as pipewire-pulse reports it
};

struct eq_sink {
	struct pw_thread_loop *loop;
	struct pw_context *context;
	struct pw_core *core;
	struct pw_registry *registry;
	struct pw_stream *capture, *playback;
	struct spa_hook capture_listener, playback_listener;
	struct spa_hook core_listener, registry_listener, metadata_listener;
	struct eq_dsp dsp;
	uint32_t rate; // of the streams, 0 = none yet
	struct pw_proxy *metadata;
	uint32_t metadata_id;
	uint32_t metadata_count; // how many there were: a restarted session manager brings a new one
	uint32_t playback_id;
	char filter_name[128], playback_name[128];
	struct eq_stream streams[EQ_MAX_STREAMS];
	struct eq_client clients[EQ_MAX_CLIENTS];
	int notify_fd;
	int gone;
	int pending_seq, done_seq;
};

static void eq_note(struct eq_sink *s) {
	ssize_t n = write(s->notify_fd, "e", 1);
	(void)n;
}

static void eq_lost(struct eq_sink *s) {
	s->gone = 1;
	eq_note(s);
	pw_thread_loop_signal(s->loop, false);
}

// ---- clients ----

static void eq_client_props(struct eq_client *c, const struct spa_dict *props) {
	const char *v;
	if (props == NULL)
		return;
	if ((v = spa_dict_lookup(props, PW_KEY_SEC_PID)))
		c->sec_pid = atoi(v);
	if ((v = spa_dict_lookup(props, PW_KEY_APP_PROCESS_ID)))
		c->app_pid = atoi(v);
}

static void eq_on_client_info(void *data, const struct pw_client_info *info) {
	struct eq_client *c = data;
	eq_client_props(c, info->props);
	eq_note(c->sink);
}

static const struct pw_client_events eq_client_events = {
	PW_VERSION_CLIENT_EVENTS,
	.info = eq_on_client_info,
};

// ---- metadata ----

static struct eq_stream *eq_find_stream(struct eq_sink *s, uint32_t id) {
	int i;
	for (i = 0; i < EQ_MAX_STREAMS; i++)
		if (s->streams[i].id == id)
			return &s->streams[i];
	return NULL;
}

static int eq_on_metadata(void *data, uint32_t subject, const char *key, const char *type, const char *value) {
	struct eq_sink *s = data;
	struct eq_stream *st = subject ? eq_find_stream(s, subject) : NULL;
	if (st == NULL || (key && !spa_streq(key, PW_KEY_TARGET_OBJECT)))
		return 0;
	sw_copy(st->target, sizeof st->target, key ? value : NULL);
	sw_copy(st->type, sizeof st->type, key ? type : NULL);
	eq_note(s);
	return 0;
}

static const struct pw_metadata_events eq_metadata_events = {
	PW_VERSION_METADATA_EVENTS,
	.property = eq_on_metadata,
};

// ---- registry ----

static void eq_on_global(void *data, uint32_t id, uint32_t permissions, const char *type, uint32_t version,
                         const struct spa_dict *props) {
	struct eq_sink *s = data;
	int i;
	(void)permissions;
	(void)version;
	if (props == NULL)
		return;
	if (spa_streq(type, PW_TYPE_INTERFACE_Node)) {
		const char *mc = spa_dict_lookup(props, PW_KEY_MEDIA_CLASS);
		const char *client = spa_dict_lookup(props, PW_KEY_CLIENT_ID);
		if (mc && id != pw_stream_get_node_id(s->playback) && spa_streq(mc, "Stream/Output/Audio")) {
			struct eq_stream *st = eq_find_stream(s, 0);
			if (st) {
				memset(st, 0, sizeof *st);
				st->id = id;
				st->client = client ? (uint32_t)atoi(client) : 0;
			}
		} else {
			return;
		}
	} else if (spa_streq(type, PW_TYPE_INTERFACE_Client)) {
		for (i = 0; i < EQ_MAX_CLIENTS && s->clients[i].proxy; i++)
			;
		if (i == EQ_MAX_CLIENTS)
			return;
		memset(&s->clients[i], 0, sizeof s->clients[i]);
		s->clients[i].sink = s;
		s->clients[i].id = id;
		eq_client_props(&s->clients[i], props);
		s->clients[i].proxy = pw_registry_bind(s->registry, id, type, PW_VERSION_CLIENT, 0);
		if (s->clients[i].proxy)
			pw_proxy_add_object_listener(s->clients[i].proxy, &s->clients[i].listener, &eq_client_events, &s->clients[i]);
	} else if (spa_streq(type, PW_TYPE_INTERFACE_Metadata)) {
		const char *name = spa_dict_lookup(props, PW_KEY_METADATA_NAME);
		if (s->metadata || name == NULL || !spa_streq(name, "default"))
			return;
		s->metadata = pw_registry_bind(s->registry, id, type, PW_VERSION_METADATA, 0);
		s->metadata_id = id;
		s->metadata_count++;
		if (s->metadata)
			pw_proxy_add_object_listener(s->metadata, &s->metadata_listener, &eq_metadata_events, s);
	} else {
		return;
	}
	eq_note(s);
}

static void eq_on_global_remove(void *data, uint32_t id) {
	struct eq_sink *s = data;
	struct eq_stream *st = eq_find_stream(s, id);
	int i;
	if (st) {
		st->id = 0;
		eq_note(s);
		return;
	}
	if (s->metadata && s->metadata_id == id) {
		// The session manager restarts; it brings a new one.
		spa_hook_remove(&s->metadata_listener);
		pw_proxy_destroy(s->metadata);
		s->metadata = NULL;
		for (i = 0; i < EQ_MAX_STREAMS; i++)
			s->streams[i].target[0] = 0;
		return;
	}
	for (i = 0; i < EQ_MAX_CLIENTS; i++)
		if (s->clients[i].proxy && s->clients[i].id == id) {
			spa_hook_remove(&s->clients[i].listener);
			pw_proxy_destroy(s->clients[i].proxy);
			s->clients[i].proxy = NULL;
			return;
		}
}

static const struct pw_registry_events eq_registry_events = {
	PW_VERSION_REGISTRY_EVENTS,
	.global = eq_on_global,
	.global_remove = eq_on_global_remove,
};

// ---- connection ----

static void eq_on_core_done(void *data, uint32_t id, int seq) {
	struct eq_sink *s = data;
	if (id == PW_ID_CORE) {
		s->done_seq = seq;
		pw_thread_loop_signal(s->loop, false);
	}
}

static void eq_on_core_error(void *data, uint32_t id, int seq, int res, const char *message) {
	(void)seq;
	(void)message;
	if (id == PW_ID_CORE && res == -EPIPE)
		eq_lost(data);
}

static const struct pw_core_events eq_core_events = {
	PW_VERSION_CORE_EVENTS,
	.done = eq_on_core_done,
	.error = eq_on_core_error,
};

// ---- the filter ----

static void eq_on_state(void *data, enum pw_stream_state old, enum pw_stream_state state, const char *error) {
	(void)old;
	(void)error;
	// Unconnected: the daemon removed the node.
	if (state == PW_STREAM_STATE_ERROR || state == PW_STREAM_STATE_UNCONNECTED)
		eq_lost(data);
	else
		pw_thread_loop_signal(((struct eq_sink *)data)->loop, false);
}

static void eq_on_param(void *data, uint32_t id, const struct spa_pod *param) {
	struct eq_sink *s = data;
	struct spa_audio_info_raw raw;
	if (id == SPA_PARAM_Format && param && spa_format_audio_raw_parse(param, &raw) >= 0)
		__atomic_store_n(&s->rate, raw.rate, __ATOMIC_RELAXED);
}

// Runs when samples came in: makes the other stream ask for its own.
static void eq_on_capture(void *data) {
	struct eq_sink *s = data;
	struct pw_buffer *b;
	if (pw_stream_trigger_process(s->playback) < 0)
		while ((b = pw_stream_dequeue_buffer(s->capture)))
			pw_stream_queue_buffer(s->capture, b);
}

static void eq_on_playback(void *data) {
	struct eq_sink *s = data;
	struct pw_buffer *in = NULL, *out, *b;
	float *x[EQD_CHANNELS];
	uint32_t frames = UINT32_MAX;
	int ch;
	while ((b = pw_stream_dequeue_buffer(s->capture))) {
		if (in)
			pw_stream_queue_buffer(s->capture, in);
		in = b;
	}
	out = pw_stream_dequeue_buffer(s->playback);
	if (in == NULL || out == NULL || in->buffer->n_datas < EQD_CHANNELS || out->buffer->n_datas < EQD_CHANNELS)
		goto done;
	for (ch = 0; ch < EQD_CHANNELS; ch++) {
		struct spa_data *from = &in->buffer->datas[ch], *to = &out->buffer->datas[ch];
		uint32_t offset, size;
		if (from->data == NULL || to->data == NULL) {
			frames = 0;
			break;
		}
		offset = SPA_MIN(from->chunk->offset, from->maxsize);
		size = SPA_MIN(from->chunk->size, from->maxsize - offset);
		frames = SPA_MIN(frames, SPA_MIN(size, to->maxsize) / (uint32_t)sizeof(float));
	}
	for (ch = 0; ch < EQD_CHANNELS; ch++) {
		struct spa_data *from = &in->buffer->datas[ch], *to = &out->buffer->datas[ch];
		x[ch] = to->data;
		if (frames)
			memcpy(x[ch], SPA_PTROFF(from->data, SPA_MIN(from->chunk->offset, from->maxsize), void), frames * sizeof(float));
		to->chunk->offset = 0;
		to->chunk->stride = sizeof(float);
		to->chunk->size = frames * sizeof(float);
	}
	if (frames) {
		eqd_set_rate(&s->dsp, __atomic_load_n(&s->rate, __ATOMIC_RELAXED));
		eqd_process(&s->dsp, x, frames);
	}
done:
	if (in)
		pw_stream_queue_buffer(s->capture, in);
	if (out)
		pw_stream_queue_buffer(s->playback, out);
}

static const struct pw_stream_events eq_capture_events = {
	PW_VERSION_STREAM_EVENTS,
	.state_changed = eq_on_state,
	.param_changed = eq_on_param,
	.process = eq_on_capture,
};

static const struct pw_stream_events eq_playback_events = {
	PW_VERSION_STREAM_EVENTS,
	.state_changed = eq_on_state,
	.process = eq_on_playback,
};

static int eq_connect(struct pw_stream *stream, enum pw_direction direction, enum pw_stream_flags flags) {
	uint8_t buffer[1024];
	struct spa_pod_builder b = SPA_POD_BUILDER_INIT(buffer, sizeof buffer);
	struct spa_audio_info_raw raw;
	const struct spa_pod *params[1];
	spa_zero(raw);
	// No rate: the streams run at whatever rate the graph has.
	raw.format = SPA_AUDIO_FORMAT_F32P;
	raw.channels = EQD_CHANNELS;
	raw.position[0] = SPA_AUDIO_CHANNEL_FL;
	raw.position[1] = SPA_AUDIO_CHANNEL_FR;
	params[0] = spa_format_audio_raw_build(&b, SPA_PARAM_EnumFormat, &raw);
	return pw_stream_connect(stream, direction, PW_ID_ANY,
	                         flags | PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_MAP_BUFFERS | PW_STREAM_FLAG_RT_PROCESS,
	                         params, 1);
}

static int eq_create_streams(struct eq_sink *s) {
	int res;
	// The class Audio/Sink/Internal keeps the filter out of the device lists
	// and from ever becoming the default device. Its levels are not the
	// user's, so the session manager must not remember them. The link group
	// says that the two belong together and must not be linked to each other.
	s->capture = pw_stream_new(s->core, "Flow Equalizer",
	                           pw_properties_new(PW_KEY_NODE_NAME, s->filter_name, PW_KEY_NODE_DESCRIPTION, "Flow Equalizer",
	                                             PW_KEY_MEDIA_CLASS, "Audio/Sink/Internal", PW_KEY_NODE_VIRTUAL, "true",
	                                             PW_KEY_NODE_GROUP, s->filter_name, PW_KEY_NODE_LINK_GROUP, s->filter_name,
	                                             "state.restore-props", "false", NULL));
	s->playback = pw_stream_new(s->core, "Flow Equalizer",
	                            pw_properties_new(PW_KEY_NODE_NAME, s->playback_name, PW_KEY_NODE_DESCRIPTION, "Flow Equalizer",
	                                              PW_KEY_MEDIA_TYPE, "Audio", PW_KEY_MEDIA_CATEGORY, "Playback",
	                                              PW_KEY_MEDIA_ROLE, "Music", PW_KEY_NODE_VIRTUAL, "true",
	                                              PW_KEY_NODE_PASSIVE, "true",
	                                              PW_KEY_NODE_GROUP, s->filter_name, PW_KEY_NODE_LINK_GROUP, s->filter_name,
	                                              "state.restore-props", "false", "state.restore-target", "false", NULL));
	if (s->capture == NULL || s->playback == NULL)
		return -errno;
	pw_stream_add_listener(s->capture, &s->capture_listener, &eq_capture_events, s);
	pw_stream_add_listener(s->playback, &s->playback_listener, &eq_playback_events, s);
	// ASYNC: this side only makes the other one run, in the same cycle.
	if ((res = eq_connect(s->capture, PW_DIRECTION_INPUT, PW_STREAM_FLAG_ASYNC)) < 0)
		return res;
	return eq_connect(s->playback, PW_DIRECTION_OUTPUT, PW_STREAM_FLAG_TRIGGER);
}

static int eq_roundtrip(struct eq_sink *s) {
	s->pending_seq = pw_core_sync(s->core, PW_ID_CORE, s->pending_seq);
	while (s->done_seq != s->pending_seq && !s->gone)
		if (pw_thread_loop_timed_wait(s->loop, 3) != 0)
			return -ETIMEDOUT;
	return s->gone ? -EPIPE : 0;
}

static void eq_close(struct eq_sink *s) {
	int i;
	if (s == NULL)
		return;
	if (s->loop)
		pw_thread_loop_stop(s->loop);
	if (s->playback) {
		spa_hook_remove(&s->playback_listener);
		pw_stream_destroy(s->playback);
	}
	if (s->capture) {
		spa_hook_remove(&s->capture_listener);
		pw_stream_destroy(s->capture);
	}
	for (i = 0; i < EQ_MAX_CLIENTS; i++)
		if (s->clients[i].proxy) {
			spa_hook_remove(&s->clients[i].listener);
			pw_proxy_destroy(s->clients[i].proxy);
		}
	if (s->metadata) {
		spa_hook_remove(&s->metadata_listener);
		pw_proxy_destroy(s->metadata);
	}
	if (s->registry) {
		spa_hook_remove(&s->registry_listener);
		pw_proxy_destroy((struct pw_proxy *)s->registry);
	}
	if (s->core) {
		spa_hook_remove(&s->core_listener);
		pw_core_disconnect(s->core);
	}
	if (s->context)
		pw_context_destroy(s->context);
	if (s->loop)
		pw_thread_loop_destroy(s->loop);
	free(s);
}

static int eq_load(struct eq_sink *s, char *err, size_t errlen) {
	int tries, res;
	s->loop = pw_thread_loop_new("flow-equalizer", NULL);
	if (s->loop)
		s->context = pw_context_new(pw_thread_loop_get_loop(s->loop),
		                            pw_properties_new(PW_KEY_APP_NAME, "Flow", PW_KEY_APP_ICON_NAME, "flow",
		                                              PW_KEY_APP_ID, "dev.azvya.flow", NULL),
		                            0);
	if (s->context == NULL || pw_thread_loop_start(s->loop) < 0) {
		snprintf(err, errlen, "cannot start the PipeWire client: %s", strerror(errno));
		return -1;
	}
	pw_thread_loop_lock(s->loop);
	s->core = pw_context_connect(s->context, NULL, 0);
	if (s->core == NULL) {
		snprintf(err, errlen, "cannot connect to the PipeWire daemon: %s", strerror(errno));
		goto fail;
	}
	pw_core_add_listener(s->core, &s->core_listener, &eq_core_events, s);
	if ((res = eq_create_streams(s)) < 0) {
		snprintf(err, errlen, "cannot create the equalizer: %s", spa_strerror(res));
		goto fail;
	}
	s->registry = pw_core_get_registry(s->core, PW_VERSION_REGISTRY, 0);
	pw_registry_add_listener(s->registry, &s->registry_listener, &eq_registry_events, s);
	for (tries = 0; tries < 300; tries++) {
		if (eq_roundtrip(s) < 0) {
			snprintf(err, errlen, "the PipeWire daemon does not answer");
			goto fail;
		}
		s->playback_id = pw_stream_get_node_id(s->playback);
		if (s->metadata && s->playback_id != SPA_ID_INVALID && pw_stream_get_node_id(s->capture) != SPA_ID_INVALID) {
			// Once more, for the clients and the metadata.
			eq_roundtrip(s);
			pw_thread_loop_unlock(s->loop);
			return 0;
		}
		pw_thread_loop_unlock(s->loop);
		usleep(10000);
		pw_thread_loop_lock(s->loop);
	}
	snprintf(err, errlen, s->metadata ? "the equalizer did not appear in the PipeWire graph"
	                                  : "no session manager is running");
fail:
	pw_thread_loop_unlock(s->loop);
	return -1;
}

// Connects and creates the filter. The names are those of its two nodes, and
// shape is copied.
static struct eq_sink *eq_open(int notify_fd, const struct eq_dsp *shape, const char *filter, const char *playback, char *err,
                               size_t errlen) {
	struct eq_sink *s;
	pw_init(NULL, NULL);
	s = calloc(1, sizeof *s);
	if (s == NULL) {
		snprintf(err, errlen, "out of memory");
		return NULL;
	}
	s->notify_fd = notify_fd;
	sw_copy(s->filter_name, sizeof s->filter_name, filter);
	sw_copy(s->playback_name, sizeof s->playback_name, playback);
	s->dsp = *shape;
	if (eq_load(s, err, errlen) < 0) {
		eq_close(s);
		return NULL;
	}
	return s;
}

static int eq_is_gone(struct eq_sink *s) {
	int gone;
	pw_thread_loop_lock(s->loop);
	gone = s->gone;
	pw_thread_loop_unlock(s->loop);
	return gone;
}

static void eq_set_gains(struct eq_sink *s, const double *gains) { eqd_set(&s->dsp, gains); }

// Sets or, with an empty value, removes the target of a node.
static int eq_set_target(struct eq_sink *s, uint32_t id, const char *type, const char *value) {
	int res = -EPIPE;
	int none = value == NULL || value[0] == 0;
	pw_thread_loop_lock(s->loop);
	if (s->metadata && !s->gone) {
		res = pw_metadata_set_property((struct pw_metadata *)s->metadata, id, PW_KEY_TARGET_OBJECT,
		                               none ? NULL : type, none ? NULL : value);
		// Close follows right behind the last call.
		eq_roundtrip(s);
	}
	pw_thread_loop_unlock(s->loop);
	return res < 0 ? res : 0;
}

struct eq_stream_info {
	uint32_t id;
	int sec_pid, app_pid;
	char target[256];
	char type[32];
};

// Copies the playback streams of the graph.
static int eq_streams(struct eq_sink *s, struct eq_stream_info *out) {
	int i, j, n = 0;
	pw_thread_loop_lock(s->loop);
	for (i = 0; i < EQ_MAX_STREAMS; i++) {
		struct eq_stream *st = &s->streams[i];
		if (st->id == 0)
			continue;
		memset(&out[n], 0, sizeof out[n]);
		out[n].id = st->id;
		memcpy(out[n].target, st->target, sizeof st->target);
		memcpy(out[n].type, st->type, sizeof st->type);
		for (j = 0; j < EQ_MAX_CLIENTS; j++)
			if (s->clients[j].proxy && s->clients[j].id == st->client) {
				out[n].sec_pid = s->clients[j].sec_pid;
				out[n].app_pid = s->clients[j].app_pid;
			}
		n++;
	}
	pw_thread_loop_unlock(s->loop);
	return n;
}

static uint32_t eq_metadata_count(struct eq_sink *s) {
	uint32_t n;
	pw_thread_loop_lock(s->loop);
	n = s->metadata_count;
	pw_thread_loop_unlock(s->loop);
	return n;
}

static uint32_t eq_playback_id(struct eq_sink *s) { return s->playback_id; }

#endif
