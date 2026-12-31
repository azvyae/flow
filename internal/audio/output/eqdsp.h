// The equalizer of eq/filter.go and eq/limiter.go in C, for the realtime
// thread of PipeWire: the same filters, the same glide, the same limiter.
// Nothing here allocates, locks, logs or makes a system call.
#ifndef FLOW_EQDSP_H
#define FLOW_EQDSP_H

#include <math.h>
#include <stdint.h>
#include <string.h>

#define EQD_BANDS 6
#define EQD_CHANNELS 2
#define EQD_BLOCK 256
#define EQD_CEILING 0.99999

enum { EQD_LOW_SHELF, EQD_PEAK, EQD_HIGH_SHELF };

struct eq_dsp {
	// fixed
	int kind[EQD_BANDS];
	double freq[EQD_BANDS], q[EQD_BANDS];
	// Written by any thread: the wanted gains in dB, the preamp last. The
	// counter is odd while they are being written.
	uint64_t goal[EQD_BANDS + 1];
	uint32_t goal_seq;
	// owned by the realtime thread
	uint32_t seen;
	uint32_t rate, step, left, idle;
	double release, limit, level;
	double gain[EQD_BANDS + 1], target[EQD_BANDS + 1];
	double c[EQD_BANDS][5];
	double h[EQD_CHANNELS][EQD_BANDS][4]; // x1 x2 y1 y2
};

// Called by one thread at a time.
static inline void eqd_set(struct eq_dsp *d, const double *gains) {
	int i;
	__atomic_fetch_add(&d->goal_seq, 1, __ATOMIC_SEQ_CST);
	for (i = 0; i <= EQD_BANDS; i++) {
		uint64_t bits;
		memcpy(&bits, &gains[i], sizeof bits);
		__atomic_store_n(&d->goal[i], bits, __ATOMIC_SEQ_CST);
	}
	__atomic_fetch_add(&d->goal_seq, 1, __ATOMIC_SEQ_CST);
}

static inline void eqd_update(struct eq_dsp *d) {
	int i;
	for (i = 0; i < EQD_BANDS; i++) {
		double a = pow(10, d->gain[i] / 40);
		double w = 2 * M_PI * d->freq[i] / d->rate;
		double c = cos(w), alpha = sin(w) / (2 * d->q[i]);
		double b0, b1, b2, a0, a1, a2;
		if (d->kind[i] == EQD_PEAK) {
			b0 = 1 + alpha * a;
			b1 = a1 = -2 * c;
			b2 = 1 - alpha * a;
			a0 = 1 + alpha / a;
			a2 = 1 - alpha / a;
		} else {
			double s = 2 * sqrt(a) * alpha;
			double flip = d->kind[i] == EQD_HIGH_SHELF ? -1 : 1;
			c *= flip;
			b0 = a * ((a + 1) - (a - 1) * c + s);
			b1 = flip * 2 * a * ((a - 1) - (a + 1) * c);
			b2 = a * ((a + 1) - (a - 1) * c - s);
			a0 = (a + 1) + (a - 1) * c + s;
			a1 = flip * -2 * ((a - 1) + (a + 1) * c);
			a2 = (a + 1) + (a - 1) * c - s;
		}
		d->c[i][0] = b0 / a0;
		d->c[i][1] = b1 / a0;
		d->c[i][2] = b2 / a0;
		d->c[i][3] = a1 / a0;
		d->c[i][4] = a2 / a0;
	}
	d->level = pow(10, d->gain[EQD_BANDS] / 20);
}

static inline uint32_t eqd_settle(const struct eq_dsp *d) { return d->rate / 4; }

static inline void eqd_set_rate(struct eq_dsp *d, uint32_t rate) {
	if (rate == 0 || rate == d->rate)
		return;
	d->rate = rate;
	d->step = rate / 1400 < 16 ? 16 : rate / 1400 > EQD_BLOCK ? EQD_BLOCK : rate / 1400;
	d->release = 1 - exp(-1 / (0.15 * rate));
	d->limit = 1;
	d->left = 0;
	memcpy(d->gain, d->target, sizeof d->gain);
	memset(d->h, 0, sizeof d->h);
	d->idle = eqd_settle(d);
	eqd_update(d);
}

// Takes over new gains, unless they are being written: then the next cycle
// does it.
static inline void eqd_fetch(struct eq_dsp *d) {
	uint32_t seq = __atomic_load_n(&d->goal_seq, __ATOMIC_SEQ_CST);
	double goal[EQD_BANDS + 1];
	int i;
	if (seq == d->seen || (seq & 1))
		return;
	for (i = 0; i <= EQD_BANDS; i++) {
		uint64_t bits = __atomic_load_n(&d->goal[i], __ATOMIC_SEQ_CST);
		memcpy(&goal[i], &bits, sizeof bits);
	}
	if (__atomic_load_n(&d->goal_seq, __ATOMIC_SEQ_CST) != seq)
		return;
	d->seen = seq;
	memcpy(d->target, goal, sizeof goal);
	d->left = (uint32_t)(0.03 * d->rate) / d->step;
	if (d->left == 0)
		d->left = 1;
}

static inline void eqd_channel(struct eq_dsp *d, float *x, uint32_t n, int ch, int all, double from) {
	double buf[EQD_BLOCK], step = (d->level - from) / n;
	uint32_t j;
	int i;
	for (j = 0; j < n; j++)
		buf[j] = x[j];
	for (i = 0; i < EQD_BANDS; i++) {
		double *h = d->h[ch][i], *c = d->c[i];
		double x1 = h[0], x2 = h[1], y1 = h[2], y2 = h[3];
		if (!all && d->gain[i] == 0) {
			// Untouched; its history is the signal itself.
			h[1] = h[3] = n > 1 ? buf[n - 2] : x1;
			h[0] = h[2] = buf[n - 1];
			continue;
		}
		for (j = 0; j < n; j++) {
			double v = buf[j];
			double y = c[0] * v + c[1] * x1 + c[2] * x2 - c[3] * y1 - c[4] * y2;
			x2 = x1;
			x1 = v;
			y2 = y1;
			y1 = y;
			buf[j] = y;
		}
		if (fabs(y1) < 1e-30 && fabs(y2) < 1e-30)
			y1 = y2 = 0; // no denormal numbers
		h[0] = x1;
		h[1] = x2;
		h[2] = y1;
		h[3] = y2;
	}
	for (j = 0; j < n; j++)
		x[j] = (float)(buf[j] * (from + step * (j + 1)));
}

static inline void eqd_limiter(struct eq_dsp *d, float *const *x, uint32_t offset, uint32_t n) {
	double g = d->limit;
	uint32_t j;
	int ch;
	if (g == 1) {
		float top = 0;
		for (ch = 0; ch < EQD_CHANNELS; ch++)
			for (j = offset; j < offset + n; j++)
				top = fmaxf(top, fabsf(x[ch][j]));
		if (top <= EQD_CEILING)
			return;
	}
	for (j = offset; j < offset + n; j++) {
		double peak = 0;
		for (ch = 0; ch < EQD_CHANNELS; ch++)
			peak = fmax(peak, fabs((double)x[ch][j]));
		g += (1 - g) * d->release;
		if (peak * g > EQD_CEILING)
			g = EQD_CEILING / peak;
		for (ch = 0; ch < EQD_CHANNELS; ch++)
			x[ch][j] = (float)(x[ch][j] * g);
	}
	d->limit = g > 0.99999 ? 1 : g;
}

// Filters n frames of planar samples in place.
static inline void eqd_process(struct eq_dsp *d, float *const *x, uint32_t n) {
	uint32_t at = 0;
	int i, ch;
	if (d->rate == 0)
		return;
	eqd_fetch(d);
	while (at < n) {
		uint32_t part = n - at < EQD_BLOCK ? n - at : EQD_BLOCK;
		double from = d->level;
		int all, flat = 1;
		if (d->left) {
			if (part > d->step)
				part = d->step;
			for (i = 0; i <= EQD_BANDS; i++)
				d->gain[i] += (d->target[i] - d->gain[i]) / d->left;
			if (--d->left == 0) {
				memcpy(d->gain, d->target, sizeof d->gain);
				d->idle = 0;
			}
			eqd_update(d);
		}
		all = d->left || d->idle < eqd_settle(d);
		if (all && !d->left)
			d->idle += part;
		for (i = 0; i <= EQD_BANDS; i++)
			flat = flat && d->gain[i] == 0;
		if (all || !flat) {
			for (ch = 0; ch < EQD_CHANNELS; ch++)
				eqd_channel(d, x[ch] + at, part, ch, all, from);
			eqd_limiter(d, x, at, part);
		} else {
			for (ch = 0; ch < EQD_CHANNELS; ch++)
				for (i = 0; i < EQD_BANDS; i++) {
					double *h = d->h[ch][i];
					h[1] = h[3] = part > 1 ? x[ch][at + part - 2] : h[0];
					h[0] = h[2] = x[ch][at + part - 1];
				}
			if (d->limit < 1)
				eqd_limiter(d, x, at, part);
		}
		at += part;
	}
}

#endif
