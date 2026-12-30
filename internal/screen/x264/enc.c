//go:build x264

#include "enc.h"

#include <stdlib.h>
#include <string.h>

/* A frame can take a quarter of a second of the rate, so a big change comes
 * soon and gets sharper after. */
static void set_rate(x264_param_t *p, int kbps, int crf) {
	p->rc.i_vbv_max_bitrate = kbps;
	p->rc.i_vbv_buffer_size = kbps / 4;
	p->rc.f_rf_constant = crf;
}

enc *enc_open(int w, int h, int kbps, int threads) {
	enc *e = calloc(1, sizeof *e);
	if (!e) return NULL;
	e->w = w;
	e->h = h;
	x264_param_t *p = &e->p;
	if (x264_param_default_preset(p, "veryfast", "zerolatency") < 0) goto fail;
	p->i_log_level = X264_LOG_NONE;
	p->i_width = w;
	p->i_height = h;
	p->i_csp = X264_CSP_I420;
	p->i_fps_num = 30;
	p->i_fps_den = 1;
	p->i_threads = threads;
	/* A key frame comes only when the browser asks for one. */
	p->i_keyint_max = X264_KEYINT_MAX_INFINITE;
	p->i_scenecut_threshold = 0;
	p->b_repeat_headers = 1;
	p->b_annexb = 1;
	p->b_vfr_input = 0;
	p->rc.i_rc_method = X264_RC_CRF;
	set_rate(p, kbps, 27);
	/* What browsers take a video for that doesn't say: BT.601, 16 to 235. */
	p->vui.b_fullrange = 0;
	p->vui.i_colorprim = 6;
	p->vui.i_transfer = 6;
	p->vui.i_colmatrix = 6;
	if (x264_param_apply_profile(p, "main") < 0) goto fail;
	if (x264_picture_alloc(&e->pic, X264_CSP_I420, w, h) < 0) goto fail;
	memset(e->pic.img.plane[0], 16, (size_t)e->pic.img.i_stride[0] * h);
	memset(e->pic.img.plane[1], 128, (size_t)e->pic.img.i_stride[1] * (h / 2));
	memset(e->pic.img.plane[2], 128, (size_t)e->pic.img.i_stride[2] * (h / 2));
	e->x = x264_encoder_open(p);
	if (!e->x) goto fail;
	return e;
fail:
	enc_close(e);
	return NULL;
}

void enc_close(enc *e) {
	if (e->x) x264_encoder_close(e->x);
	if (e->pic.img.plane[0]) x264_picture_clean(&e->pic);
	free(e);
}

static inline int clamp(int v, int lo, int hi) { return v < lo ? lo : v > hi ? hi : v; }

/* Each pixel of the frame is the average of the part of the screen under it,
 * with the pixels at its edges counted by how much of them is in it. Weights
 * are in 256ths of a pixel, so a pixel's share of a row or column is 1 to
 * 256. */
static void scale_row(const enc *e, uint32_t *restrict sum, const uint8_t *src, int stride, int x0, int y0, int x1, int y1,
		int sw, int sh, int tx0, int tx1, int ty, uint8_t *out) {
	int n = (x1 - x0) * 4;
	int64_t top = (int64_t)ty * sh * 256 / e->h, bottom = (int64_t)(ty + 1) * sh * 256 / e->h;
	uint32_t high = 0;
	memset(sum, 0, n * sizeof *sum);
	for (int y = top >> 8; (int64_t)y << 8 < bottom; y++) {
		int64_t a = (int64_t)y << 8, b = a + 256;
		uint32_t w = (uint32_t)((b < bottom ? b : bottom) - (a > top ? a : top));
		const uint8_t *row = src + (size_t)(clamp(y, y0, y1 - 1) - y0) * stride;
		for (int i = 0; i < n; i++) sum[i] += row[i] * w;
		high += w;
	}
	uint64_t last = 0;
	double share = 0;
	for (int tx = tx0; tx < tx1; tx++) {
		int64_t left = (int64_t)tx * sw * 256 / e->w, right = (int64_t)(tx + 1) * sw * 256 / e->w;
		uint64_t b = 0, g = 0, r = 0;
		uint32_t wide = 0;
		for (int x = left >> 8; (int64_t)x << 8 < right; x++) {
			int64_t c = (int64_t)x << 8, d = c + 256;
			uint32_t w = (uint32_t)((d < right ? d : right) - (c > left ? c : left));
			const uint32_t *px = sum + (clamp(x, x0, x1 - 1) - x0) * 4;
			b += (uint64_t)px[0] * w;
			g += (uint64_t)px[1] * w;
			r += (uint64_t)px[2] * w;
			wide += w;
		}
		uint64_t all = (uint64_t)high * wide;
		if (all != last) {
			last = all;
			share = 1.0 / (double)all;
		}
		*out++ = (uint8_t)((double)(int64_t)b * share + 0.5);
		*out++ = (uint8_t)((double)(int64_t)g * share + 0.5);
		*out++ = (uint8_t)((double)(int64_t)r * share + 0.5);
		*out++ = 0;
	}
}

static void luma_row(uint8_t *restrict y, const uint8_t *restrict bgr, int n) {
	for (int i = 0; i < n; i++)
		y[i] = (uint8_t)((25 * bgr[i * 4] + 129 * bgr[i * 4 + 1] + 66 * bgr[i * 4 + 2] + 4224) >> 8);
}

static void chroma_row(uint8_t *restrict u, uint8_t *restrict v, const uint8_t *restrict one, const uint8_t *restrict two, int n) {
	for (int i = 0; i < n; i++) {
		int b = one[i * 8] + one[i * 8 + 4] + two[i * 8] + two[i * 8 + 4];
		int g = one[i * 8 + 1] + one[i * 8 + 5] + two[i * 8 + 1] + two[i * 8 + 5];
		int r = one[i * 8 + 2] + one[i * 8 + 6] + two[i * 8 + 2] + two[i * 8 + 6];
		u[i] = (uint8_t)((112 * b - 74 * g - 38 * r + (128 << 10) + 512) >> 10);
		v[i] = (uint8_t)((112 * r - 94 * g - 18 * b + (128 << 10) + 512) >> 10);
	}
}

void enc_convert(const enc *e, const uint8_t *src, int stride, int x0, int y0, int x1, int y1,
		int sw, int sh, int tx0, int ty0, int tx1, int ty1) {
	int same = sw == e->w && sh == e->h, n = tx1 - tx0;
	/* A row of the screen summed up, then two rows of the frame. */
	uint32_t *sum = NULL;
	uint8_t *rows = NULL;
	if (!same) {
		size_t len = (size_t)(x1 - x0) * 4 * sizeof *sum;
		sum = malloc(len + (size_t)n * 4 * 2);
		if (!sum) return;
		rows = (uint8_t *)sum + len;
	}
	const x264_image_t *im = &e->pic.img;
	for (int ty = ty0; ty < ty1; ty += 2) {
		const uint8_t *row[2];
		for (int k = 0; k < 2; k++) {
			if (same) {
				row[k] = src + (size_t)(ty + k - y0) * stride + (size_t)(tx0 - x0) * 4;
			} else {
				uint8_t *out = rows + (size_t)k * n * 4;
				scale_row(e, sum, src, stride, x0, y0, x1, y1, sw, sh, tx0, tx1, ty + k, out);
				row[k] = out;
			}
			luma_row(im->plane[0] + (size_t)(ty + k) * im->i_stride[0] + tx0, row[k], n);
		}
		chroma_row(im->plane[1] + (size_t)(ty / 2) * im->i_stride[1] + tx0 / 2,
			im->plane[2] + (size_t)(ty / 2) * im->i_stride[2] + tx0 / 2, row[0], row[1], n / 2);
	}
	free(sum);
}

int enc_encode(enc *e, int key, int kbps, int crf, uint8_t **out) {
	if (e->p.rc.i_vbv_max_bitrate != kbps || e->p.rc.f_rf_constant != crf) {
		set_rate(&e->p, kbps, crf);
		if (x264_encoder_reconfig(e->x, &e->p) < 0) return -1;
	}
	e->pic.i_pts = e->pts++;
	e->pic.i_type = key ? X264_TYPE_IDR : X264_TYPE_AUTO;
	x264_nal_t *nal;
	int count;
	x264_picture_t done;
	int size = x264_encoder_encode(e->x, &nal, &count, &e->pic, &done);
	if (size > 0) *out = nal[0].p_payload;
	return size;
}
