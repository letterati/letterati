// A minimal C ABI over libopus, dr_mp3 and dr_wav for internal/voices/opus. One module
// instance turns one MP3 or WAV file into Opus packets, so the state is global and never
// freed: the host drops the whole instance afterwards.
#include <math.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include <opus.h>

#define DR_MP3_IMPLEMENTATION
#define DR_MP3_NO_STDIO
#include <dr_mp3.h>
#define DR_WAV_IMPLEMENTATION
#define DR_WAV_NO_STDIO
#include <dr_wav.h>

#define OPUSW_EXPORT(name) __attribute__((export_name(#name))) name

enum {
    OPUSW_OK = 0,
    OPUSW_ERR_STATE = -1,
    OPUSW_ERR_ALLOC = -2,
    OPUSW_ERR_LOAD = -3,
    OPUSW_ERR_RATE = -4,
    OPUSW_ERR_EMPTY = -5,
    OPUSW_ERR_ENCODE = -6,
};

// What comes out: one channel of 48,000 samples a second, in packets of 20 ms.
#define RATE 48000
#define FRAME 960
#define MAX_PACKET 1275
#define MAX_CHANNELS 8

// The resampler takes TAPS samples of the source for each that comes out, weighed by a
// sinc under a Kaiser window. That is far below what can be heard of speech.
#define HALF 32
#define TAPS (2 * HALF)
#define HELD 4096
// How many different places between two samples of the source there may be: enough for
// every rate that MP3 has, and for all that are a multiple of 25.
#define MAX_PHASES 1920

static drmp3 mp3;
static drwav wav;
static int is_wav;
static uint32_t channels, rate;

static float mixed[1024 * MAX_CHANNELS];

static float src[HELD];
// The place in the source of src[0], and how many samples the source had so far.
static int64_t base, total;
static uint32_t held;
static int ended;

static float* weights;
static uint32_t phases, step;

static uint8_t* out;
static uint32_t out_cap;
// info[0] bytes of packets, info[1] samples before the first that counts, info[2] samples
// that count.
static uint32_t info[3];

void* OPUSW_EXPORT(opusw_alloc)(uint32_t n) { return malloc(n); }

uint32_t* OPUSW_EXPORT(opusw_info)(void) { return info; }

uint8_t* OPUSW_EXPORT(opusw_packets)(void) { return out; }

// decode reads up to n samples of the source, all channels as one; 0 at its end.
static uint32_t decode(float* to, uint32_t n) {
    if (n > 1024) n = 1024;
    n = is_wav ? (uint32_t)drwav_read_pcm_frames_f32(&wav, n, mixed) : (uint32_t)drmp3_read_pcm_frames_f32(&mp3, n, mixed);
    for (uint32_t i = 0; i < n; i++) {
        float sum = 0;
        for (uint32_t c = 0; c < channels; c++) sum += mixed[i * channels + c];
        sum /= (float)channels;
        to[i] = sum >= -1 && sum <= 1 ? sum : sum > 1 ? 1 : sum < -1 ? -1 : 0; // the last for what is no number
    }
    return n;
}

// fill sees to it that the samples from first to last are held, with silence before and
// after the source.
static void fill(int64_t first, int64_t last) {
    if (last < base + held) return;
    uint32_t gone = (uint32_t)(first - base);
    held -= gone;
    memmove(src, src + gone, held * sizeof *src);
    base = first;
    while (held < HELD && !ended) {
        uint32_t n = decode(src + held, HELD - held);
        if (n == 0) ended = 1;
        held += n;
        total += n;
    }
    memset(src + held, 0, (HELD - held) * sizeof *src);
    held = HELD;
}

static double bessel(double x) {
    double sum = 1, term = 1;
    for (int k = 1; k < 40; k++) {
        term *= (x / 2 / k) * (x / 2 / k);
        sum += term;
    }
    return sum;
}

static int weigh(void) {
    uint32_t a = RATE, b = rate;
    while (b) {
        uint32_t t = a % b;
        a = b;
        b = t;
    }
    phases = RATE / a;
    step = rate / a;
    if (phases > MAX_PHASES) return OPUSW_ERR_RATE;
    weights = malloc(phases * TAPS * sizeof *weights);
    if (!weights) return OPUSW_ERR_ALLOC;
    const double beta = 8, cut = 0.95 * (rate > RATE ? (double)RATE / rate : 1);
    for (uint32_t p = 0; p < phases; p++) {
        double sum = 0, w[TAPS];
        for (int j = 0; j < TAPS; j++) {
            double d = j - (HALF - 1) - (double)p / phases, x = M_PI * cut * d, r = d / HALF;
            w[j] = (x == 0 ? 1 : sin(x) / x) * bessel(beta * sqrt(r * r < 1 ? 1 - r * r : 0));
            sum += w[j];
        }
        for (int j = 0; j < TAPS; j++) weights[p * TAPS + j] = (float)(w[j] / sum);
    }
    return OPUSW_OK;
}

// sample is one of those that come out. It returns 0 once the source is over.
static int sample(int64_t k, float* to) {
    int64_t at = k * step / phases;
    fill(at - (HALF - 1), at + HALF);
    if (ended && at >= total) return 0;
    if (rate == RATE) {
        *to = src[at - base];
        return 1;
    }
    const float *w = weights + (k * step % phases) * TAPS, *x = src + (at - (HALF - 1) - base);
    float sum = 0;
    for (int j = 0; j < TAPS; j++) sum += w[j] * x[j];
    *to = sum;
    return 1;
}

static int room(uint32_t n) {
    if (info[0] + n <= out_cap) return 1;
    uint32_t cap = out_cap ? 2 * out_cap : 256 << 10;
    uint8_t* more = realloc(out, cap);
    if (!more) return 0;
    out = more;
    out_cap = cap;
    return 1;
}

static OpusEncoder* enc;
// How many samples went into the encoder, silence behind the source included.
static int64_t given;
static int over;

// opusw_open begins with the file that the host wrote at data.
int32_t OPUSW_EXPORT(opusw_open)(const uint8_t* data, uint32_t size, int32_t bitrate) {
    if (enc) return OPUSW_ERR_STATE;
    is_wav = size >= 4 && (!memcmp(data, "RIFF", 4) || !memcmp(data, "RF64", 4));
    if (is_wav) {
        if (!drwav_init_memory(&wav, data, size, NULL)) return OPUSW_ERR_LOAD;
        channels = wav.channels;
        rate = wav.sampleRate;
    } else {
        if (!drmp3_init_memory(&mp3, data, size, NULL)) return OPUSW_ERR_LOAD;
        channels = mp3.channels;
        rate = mp3.sampleRate;
    }
    if (channels == 0 || channels > MAX_CHANNELS) return OPUSW_ERR_LOAD;
    if (rate < 8000 || rate > 4 * RATE) return OPUSW_ERR_RATE;
    int32_t bad = weigh();
    if (bad) return bad;
    base = -HALF;
    held = HALF;

    int err;
    enc = opus_encoder_create(RATE, 1, OPUS_APPLICATION_AUDIO, &err);
    if (err != OPUS_OK) return OPUSW_ERR_ALLOC;
    opus_int32 ahead = 0;
    if (opus_encoder_ctl(enc, OPUS_SET_BITRATE(bitrate)) || opus_encoder_ctl(enc, OPUS_SET_SIGNAL(OPUS_SIGNAL_VOICE)) ||
        opus_encoder_ctl(enc, OPUS_SET_COMPLEXITY(10)) || opus_encoder_ctl(enc, OPUS_GET_LOOKAHEAD(&ahead)))
        return OPUSW_ERR_ENCODE;
    info[1] = (uint32_t)ahead;
    return OPUSW_OK;
}

// opusw_more makes the packets of the next second, each behind its length in two bytes, the
// lower one first. It returns 1 while there is more to come: the host looks at its clock in
// between, since to have wazero do so within makes all of this five times as slow.
int32_t OPUSW_EXPORT(opusw_more)(void) {
    if (!enc) return OPUSW_ERR_STATE;
    float pcm[FRAME];
    for (int f = 0; f < RATE / FRAME; f++) {
        // What goes in comes out so many samples later, so that much silence follows it.
        if (over && given >= (int64_t)info[2] + info[1]) return info[2] ? OPUSW_OK : OPUSW_ERR_EMPTY;
        for (int i = 0; i < FRAME; i++) {
            if (!over && sample(info[2], &pcm[i])) info[2]++;
            else over = 1, pcm[i] = 0;
        }
        given += FRAME;
        if (!room(2 + MAX_PACKET)) return OPUSW_ERR_ALLOC;
        opus_int32 n = opus_encode_float(enc, pcm, FRAME, out + info[0] + 2, MAX_PACKET);
        if (n <= 0) return OPUSW_ERR_ENCODE;
        out[info[0]] = (uint8_t)n;
        out[info[0] + 1] = (uint8_t)(n >> 8);
        info[0] += 2 + (uint32_t)n;
    }
    return 1;
}
