// The realtime side of a stream, in C, for the backends whose device
// callback is called by a C library on its own realtime thread (PipeWire,
// Core Audio). It takes frames out of the ring that the Go side fills,
// converts them to the device encoding and applies the gain.
//
// Nothing here allocates, locks, logs or makes a system call, and no Go code
// runs on the realtime thread. The arithmetic is the same as in render.go; a
// test compares the two.
#ifndef FLOW_RT_H
#define FLOW_RT_H

#include <math.h>
#include <stdint.h>
#include <string.h>

#if !defined(__BYTE_ORDER__) || __BYTE_ORDER__ != __ORDER_LITTLE_ENDIAN__
#error "flow: the audio output code assumes a little-endian machine"
#endif

// Mirror of ring.State in ring/ring.go. A Go test pins the offsets.
struct flow_ring_state {
	// written by the producer (Go)
	uint64_t write;
	uint64_t skip;
	uint64_t limit;
	uint32_t final;
	uint8_t pad0[36];
	// written by the consumer (this file)
	uint64_t read;
	uint64_t underruns;
	uint32_t busy;
	uint8_t pad1[44];
};
_Static_assert(sizeof(struct flow_ring_state) == 128, "ring state layout differs from Go");

enum { FLOW_S16 = 1, FLOW_S24 = 2, FLOW_S32 = 3, FLOW_F32 = 4 };

struct flow_rt {
	struct flow_ring_state *st;
	int32_t *data;      // ring storage, mask + 1 samples
	uint64_t mask;
	uint32_t channels;
	uint32_t src_bits;  // valid bits of an integer source sample
	uint32_t src_float; // the source samples are float32 bit patterns
	uint32_t enc;       // FLOW_S16 ...
	uint32_t exact;     // unity gain is a plain copy (see output.Lossless)
	uint64_t gain;      // target gain as the bits of a double; atomic
	uint32_t dithered;  // the last block went through the dither path; atomic
	// owned by the callback
	double current;
	uint32_t rng;
	uint32_t primed; // a block was rendered: gain changes are ramped from now on
};

static inline uint32_t flow_enc_bytes(uint32_t enc) {
	return enc == FLOW_S16 ? 2 : enc == FLOW_S24 ? 3 : 4;
}

static inline void flow_rt_init(struct flow_rt *rt) {
	double one = 1.0;
	memcpy(&rt->gain, &one, sizeof one);
	rt->current = 1.0;
	rt->rng = 0x9e3779b9u;
	rt->dithered = 0;
	rt->primed = 0;
}

// Makes the gain ramp up from silence over the first block.
static inline void flow_rt_fade_in(struct flow_rt *rt) {
	rt->current = 0.0;
	rt->primed = 1;
}

static inline void flow_rt_set_gain(struct flow_rt *rt, double g) {
	uint64_t bits;
	memcpy(&bits, &g, sizeof bits);
	__atomic_store_n(&rt->gain, bits, __ATOMIC_SEQ_CST);
}

// Copies n words at unity gain into an encoding that holds them exactly.
static inline void flow_copy_exact(const struct flow_rt *rt, uint8_t *dst, const int32_t *w, uint64_t n) {
	uint64_t i;
	if (rt->src_float) {
		memcpy(dst, w, n * 4);
		return;
	}
	switch (rt->enc) {
	case FLOW_S16: {
		uint32_t shift = 16 - rt->src_bits;
		for (i = 0; i < n; i++) {
			int16_t v = (int16_t)((uint32_t)w[i] << shift);
			memcpy(dst + 2 * i, &v, 2);
		}
		break;
	}
	case FLOW_S24: {
		uint32_t shift = 24 - rt->src_bits;
		for (i = 0; i < n; i++) {
			uint32_t v = (uint32_t)w[i] << shift;
			dst[3 * i] = (uint8_t)v;
			dst[3 * i + 1] = (uint8_t)(v >> 8);
			dst[3 * i + 2] = (uint8_t)(v >> 16);
		}
		break;
	}
	case FLOW_S32: {
		uint32_t shift = 32 - rt->src_bits;
		if (shift == 0) {
			memcpy(dst, w, n * 4);
			break;
		}
		for (i = 0; i < n; i++) {
			uint32_t v = (uint32_t)w[i] << shift;
			memcpy(dst + 4 * i, &v, 4);
		}
		break;
	}
	default: { // FLOW_F32: exact for sources of up to 24 bits
		float scale = 1.0f / (float)((int64_t)1 << (rt->src_bits - 1));
		for (i = 0; i < n; i++) {
			float f = (float)w[i] * scale;
			memcpy(dst + 4 * i, &f, 4);
		}
	}
	}
}

// Writes n words with a gain that moves by step per frame. Integer output
// gets triangular dither of one device LSB before rounding.
#if defined(__GNUC__) && !defined(__clang__)
__attribute__((optimize("fp-contract=off")))
#endif
static inline void flow_scale(struct flow_rt *rt, uint8_t *dst, const int32_t *w, uint64_t n,
                               double from, double step, uint64_t frame) {
#if defined(__clang__)
#pragma STDC FP_CONTRACT OFF
#endif
	uint32_t ch = rt->channels;
	uint32_t rng = rt->rng;
	uint32_t bits = rt->enc == FLOW_F32 ? 32 : flow_enc_bytes(rt->enc) * 8;
	double to_device;
	double hi = (double)(((int64_t)1 << (bits - 1)) - 1);
	double lo = -hi - 1.0;
	uint64_t i;
	if (rt->enc == FLOW_F32)
		to_device = rt->src_float ? 1.0 : ldexp(1.0, 1 - (int)rt->src_bits);
	else if (rt->src_float)
		to_device = (double)((int64_t)1 << (bits - 1));
	else
		to_device = ldexp(1.0, (int)bits - (int)rt->src_bits);
	for (i = 0; i < n; i++) {
		double g = from + step * (double)(frame + i / ch + 1);
		double x, y, u1, u2;
		int32_t v;
		if (rt->src_float) {
			float f;
			memcpy(&f, &w[i], 4);
			x = (double)f;
		} else {
			x = (double)w[i];
		}
		y = x * g * to_device;
		if (rt->enc == FLOW_F32) {
			float f = (float)y;
			memcpy(dst + 4 * i, &f, 4);
			continue;
		}
		rng ^= rng << 13;
		rng ^= rng >> 17;
		rng ^= rng << 5;
		u1 = (double)(rng >> 8) * (1.0 / 16777216.0);
		rng ^= rng << 13;
		rng ^= rng >> 17;
		rng ^= rng << 5;
		u2 = (double)(rng >> 8) * (1.0 / 16777216.0);
		y = floor(y + (u1 - u2) + 0.5);
		if (y > hi)
			y = hi;
		else if (y < lo)
			y = lo;
		v = (int32_t)y;
		switch (rt->enc) {
		case FLOW_S16: {
			int16_t s = (int16_t)v;
			memcpy(dst + 2 * i, &s, 2);
			break;
		}
		case FLOW_S24:
			dst[3 * i] = (uint8_t)v;
			dst[3 * i + 1] = (uint8_t)(v >> 8);
			dst[3 * i + 2] = (uint8_t)(v >> 16);
			break;
		default:
			memcpy(dst + 4 * i, &v, 4);
		}
	}
	rt->rng = rng;
}

// Fills dst with `frames` frames and returns how many came from the ring;
// the rest is silence. This is the body of the device callback.
static inline uint32_t flow_rt_render(struct flow_rt *rt, uint8_t *dst, uint32_t frames) {
	struct flow_ring_state *st = rt->st;
	uint32_t ch = rt->channels;
	uint32_t sample = flow_enc_bytes(rt->enc);
	uint64_t size = rt->mask + 1;
	uint64_t r, s, end, w, n, at, first, got;
	uint64_t gain_bits;
	double target, from;
	uint32_t final;

	__atomic_fetch_add(&st->busy, 1, __ATOMIC_SEQ_CST);
	r = __atomic_load_n(&st->read, __ATOMIC_SEQ_CST);
	s = __atomic_load_n(&st->skip, __ATOMIC_SEQ_CST);
	if (s > r) {
		r = s;
		__atomic_store_n(&st->read, r, __ATOMIC_SEQ_CST);
	}
	// limit is loaded before write: see ring.Truncate.
	end = __atomic_load_n(&st->limit, __ATOMIC_SEQ_CST);
	w = __atomic_load_n(&st->write, __ATOMIC_SEQ_CST);
	if (w < end)
		end = w;
	final = __atomic_load_n(&st->final, __ATOMIC_SEQ_CST);

	n = end > r ? end - r : 0;
	if (n > (uint64_t)frames * ch)
		n = (uint64_t)frames * ch;
	n -= n % ch;
	got = n / ch;
	at = r & rt->mask;
	first = n < size - at ? n : size - at;

	gain_bits = __atomic_load_n(&rt->gain, __ATOMIC_SEQ_CST);
	memcpy(&target, &gain_bits, sizeof target);
	// A gain set before the first block applies from the first sample.
	from = rt->primed ? rt->current : target;
	if (n == 0) {
		// nothing to convert
	} else if (from == 1.0 && target == 1.0 && rt->exact) {
		flow_copy_exact(rt, dst, rt->data + at, first);
		flow_copy_exact(rt, dst + first * sample, rt->data, n - first);
		__atomic_store_n(&rt->dithered, 0, __ATOMIC_RELAXED);
	} else if (from == 0.0 && target == 0.0) {
		memset(dst, 0, n * sample);
		__atomic_store_n(&rt->dithered, 0, __ATOMIC_RELAXED);
	} else {
		double step = (target - from) / (double)got;
		flow_scale(rt, dst, rt->data + at, first, from, step, 0);
		flow_scale(rt, dst + first * sample, rt->data, n - first, from, step, first / ch);
		__atomic_store_n(&rt->dithered, rt->enc != FLOW_F32, __ATOMIC_RELAXED);
	}
	if (got) {
		rt->primed = 1;
		rt->current = target;
	}
	if (got < frames)
		memset(dst + n * sample, 0, ((uint64_t)frames * ch - n) * sample);

	if (n)
		__atomic_fetch_add(&st->read, n, __ATOMIC_SEQ_CST);
	if (got < frames && !final)
		__atomic_fetch_add(&st->underruns, 1, __ATOMIC_SEQ_CST);
	__atomic_fetch_add(&st->busy, 1, __ATOMIC_SEQ_CST);
	return (uint32_t)got;
}

#endif
