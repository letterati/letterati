// A minimal C ABI over ThorVG for internal/space/daemon/thorvg. One module
// instance renders one sticker, so the state is global and never freed: the
// host drops the whole instance afterwards.
#include <stdint.h>
#include <stdlib.h>
#include <thorvg.h>

using namespace tvg;

#define TVGW_EXPORT(name) extern "C" __attribute__((export_name(#name)))

enum {
    TVGW_OK = 0,
    TVGW_ERR_INIT = -1,
    TVGW_ERR_ALLOC = -2,
    TVGW_ERR_LOAD = -3,
    TVGW_ERR_SIZE = -4,
    TVGW_ERR_STATE = -5,
    TVGW_ERR_FRAME = -6,
    TVGW_ERR_DRAW = -7,
};

// Larger targets are refused before anything is allocated.
static const uint32_t kMaxSide = 2048;

static Animation* anim;
static Picture* pic;
static SwCanvas* canvas;
static uint32_t* pixels;
static uint32_t width, height;

// info[0] total frames, info[1] duration in seconds, info[2..3] the
// Lottie's own width and height.
static float info[4];

TVGW_EXPORT(tvgw_alloc) void* tvgw_alloc(uint32_t n) { return malloc(n); }

TVGW_EXPORT(tvgw_info) float* tvgw_info() { return info; }

TVGW_EXPORT(tvgw_pixels) uint32_t* tvgw_pixels() { return pixels; }

// tvgw_load parses a Lottie JSON document that the host wrote at data.
TVGW_EXPORT(tvgw_load) int32_t tvgw_load(const char* data, uint32_t size) {
    if (anim) return TVGW_ERR_STATE;
    if (Initializer::init(0) != Result::Success) return TVGW_ERR_INIT;
    anim = Animation::gen();
    if (!anim) return TVGW_ERR_ALLOC;
    pic = anim->picture();
    if (pic->load(data, size, "lottie+json", nullptr, true) != Result::Success) return TVGW_ERR_LOAD;
    info[0] = anim->totalFrame();
    info[1] = anim->duration();
    pic->size(&info[2], &info[3]);
    return TVGW_OK;
}

// tvgw_render draws frame no into a w×h straight-alpha RGBA buffer (byte
// order R, G, B, A), fitting the animation inside and centring it. The size
// is fixed by the first call.
TVGW_EXPORT(tvgw_render) int32_t tvgw_render(float no, uint32_t w, uint32_t h) {
    if (!pic) return TVGW_ERR_STATE;
    if (!canvas) {
        if (w == 0 || h == 0 || w > kMaxSide || h > kMaxSide) return TVGW_ERR_SIZE;
        if (!(info[2] > 0 && info[3] > 0)) return TVGW_ERR_SIZE;
        pixels = static_cast<uint32_t*>(malloc(size_t(w) * h * 4));
        if (!pixels) return TVGW_ERR_ALLOC;
        width = w;
        height = h;
        canvas = SwCanvas::gen();
        if (!canvas) return TVGW_ERR_ALLOC;
        if (canvas->target(pixels, w, w, h, ColorSpace::ABGR8888S) != Result::Success) return TVGW_ERR_INIT;
        float scale = float(w) / info[2];
        if (float(h) / info[3] < scale) scale = float(h) / info[3];
        pic->size(info[2] * scale, info[3] * scale);
        pic->translate((float(w) - info[2] * scale) / 2, (float(h) - info[3] * scale) / 2);
        if (canvas->add(pic) != Result::Success) return TVGW_ERR_STATE;
    } else if (w != width || h != height) {
        return TVGW_ERR_SIZE;
    }
    // InsufficientCondition only means the frame did not change.
    auto r = anim->frame(no);
    if (r != Result::Success && r != Result::InsufficientCondition) return TVGW_ERR_FRAME;
    if (canvas->update() != Result::Success) return TVGW_ERR_DRAW;
    if (canvas->draw(true) != Result::Success) return TVGW_ERR_DRAW;
    if (canvas->sync() != Result::Success) return TVGW_ERR_DRAW;
    return TVGW_OK;
}
