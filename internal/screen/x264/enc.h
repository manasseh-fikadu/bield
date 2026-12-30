#include <stdint.h>
#include <x264.h>

typedef struct {
	x264_t *x;
	x264_param_t p;
	x264_picture_t pic;
	int w, h;
	int64_t pts;
} enc;

enc *enc_open(int w, int h, int kbps, int threads);
void enc_close(enc *e);

/* Draws part of a screen of sw by sh pixels into the next frame: the frame's
 * pixels from (tx0, ty0) up to (tx1, ty1), all even. src holds the screen's
 * pixels from (x0, y0) up to (x1, y1), as blue, green, red and a spare byte. Calls
 * for parts that don't overlap can run at once. */
void enc_convert(const enc *e, const uint8_t *src, int stride, int x0, int y0, int x1, int y1,
	int sw, int sh, int tx0, int ty0, int tx1, int ty1);

/* Encodes the frame, and returns its size, or -1. */
int enc_encode(enc *e, int key, int kbps, int crf, uint8_t **out);
