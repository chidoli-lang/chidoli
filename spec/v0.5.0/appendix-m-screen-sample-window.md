# Appendix M. Game on the screen: the window

One more C program for the library of [Appendix L](appendix-l-screen-sample.md), to play the game. It needs SDL3, a library for windows that is not part of Chidoli, and is linked with it, with `play.o` and with `-lm`. The tests do not compile it, and 15.5 does not ask for it: it is compiled and played by hand before this version is accepted.

After a stop, or when the health is 0, the last picture stays with a line of text (or parts of two, had the game stopped while it drew), and R opens the block again. `play_open` may do that whether the old world is open or closed; its old pointer is given up first (35.9).

`window.c`:

```c
// The same game in a window: arrows walk, space shoots, X stops on purpose, R starts again, Escape leaves.
#include "play.h"
#include <SDL3/SDL.h>
#include <SDL3/SDL_main.h>
#include <stdlib.h>

enum { WORK = 65536, BLOCK = 65536, RECTS = 433, SCALE = 6 };

static bool color(SDL_Renderer *r, uint32_t c) {
    return SDL_SetRenderDrawColor(r, c >> 16 & 255, c >> 8 & 255, c & 255, 255);
}

static bool show(SDL_Renderer *r, const struct Rect *rects, int64_t count, const struct Status *s, const char *text) {
    if (!color(r, 0) || !SDL_RenderClear(r) || !SDL_SetRenderScale(r, SCALE, SCALE)) return false;
    for (int64_t i = 0; i < count; i++) {
        const SDL_FRect f = {(float)rects[i].x, (float)rects[i].y, (float)rects[i].width, (float)rects[i].height};
        if (!color(r, rects[i].color) || !SDL_RenderFillRect(r, &f)) return false;
    }
    return SDL_SetRenderScale(r, 2, 2) && color(r, 0xffffff)
        && SDL_RenderDebugTextFormat(r, 4, 4, "SCORE %lld  LIFE %lld  %s", (long long)s->score, (long long)s->health, text)
        && SDL_RenderPresent(r);
}

int main(int argc, char **argv) {
    (void)argc, (void)argv;
    static struct Rect rects[RECTS];
    struct Status status = {0};
    struct game_World *world = NULL;
    int64_t count = 0;
    SDL_Window *window = NULL;
    SDL_Renderer *renderer = NULL;
    void *work = malloc(WORK), *block = malloc(BLOCK);
    int32_t code = work && block ? play_start(work, WORK, 1 << 20) : -4;
    if (!code) code = play_open(block, BLOCK, &world);
    if (code || !SDL_Init(SDL_INIT_VIDEO) || !SDL_CreateWindowAndRenderer("Chidoli", 160 * SCALE, 96 * SCALE, 0, &window, &renderer)) {
        SDL_Log("no game: %d %s", (int)code, SDL_GetError());
        return 1;
    }

    const uint64_t frame = SDL_NS_PER_SECOND / 60;
    uint64_t next = SDL_GetTicksNS();
    bool fault = false, again = false, leave = false, failed = false;
    char text[48] = "";
    while (!leave) {
        for (SDL_Event e; SDL_PollEvent(&e);) {
            if (e.type == SDL_EVENT_QUIT) leave = true;
            if (e.type != SDL_EVENT_KEY_DOWN || e.key.repeat) continue;
            if (e.key.scancode == SDL_SCANCODE_ESCAPE) leave = true;
            if (e.key.scancode == SDL_SCANCODE_X) fault = true;
            if (e.key.scancode == SDL_SCANCODE_R) again = true;
        }
        if (again) {
            // The old world may be open or closed by a stop: its block is opened anew either way.
            world = NULL;
            code = play_open(block, BLOCK, &world);
            if (code) SDL_snprintf(text, sizeof text, "OPEN FAILED %d, PRESS R", (int)code);
            else text[0] = 0;
        }
        if (!code && (again || status.health > 0 || status.frame == 0)) {
            const bool *key = SDL_GetKeyboardState(NULL);
            const struct game_Input input = {key[SDL_SCANCODE_RIGHT] - key[SDL_SCANCODE_LEFT], key[SDL_SCANCODE_DOWN] - key[SDL_SCANCODE_UP], key[SDL_SCANCODE_SPACE], 0};
            code = play_step(world, &input, fault, rects, RECTS, &status, &count);
            if (code > 0) SDL_snprintf(text, sizeof text, "STOP %d, PRESS R", (int)code);
            else if (code) SDL_snprintf(text, sizeof text, "STEP FAILED %d, PRESS R", (int)code);
            else if (status.health <= 0) SDL_snprintf(text, sizeof text, "THE END, PRESS R");
        }
        fault = again = false;
        if (!show(renderer, rects, count, &status, text)) {
            SDL_Log("drawing failed: %s", SDL_GetError());
            failed = true;
            break;
        }

        // 60 frames in a second. After a long pause the game goes on from now.
        next += frame;
        const uint64_t now = SDL_GetTicksNS();
        if (next > now) SDL_DelayNS(next - now);
        else if (now - next > 10 * frame) next = now;
    }
    SDL_DestroyRenderer(renderer);
    SDL_DestroyWindow(window);
    SDL_Quit();
    free(block);
    free(work);
    return failed ? 1 : 0;
}
```
