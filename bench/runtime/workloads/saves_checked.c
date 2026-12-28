#include "common.h"
#include <math.h>
#include <stddef.h>

#define MAX_ENEMIES 64
#define MAX_SHOTS 128
#define MAX_PLACES 60

#define COUNT 800
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 3363 + 16*MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(3363 + 16 * MEASURED_FRAMES))
/* Rule 11.3: run_steps = 5539 */
#define COST_RUN_STEPS ((int64_t)5539)

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

static int64_t chd_used = 0;
static int64_t chd_open = 0;
static uint32_t chd_pool_count = 0;

typedef struct {
    uint32_t id;
    uint32_t slot;
    uint32_t gen;
} chd_handle;

typedef struct {
    uint32_t tag;
    chd_handle val;
} OptHandle;

typedef struct {
    float x;
    float y;
    float vx;
    float vy;
    int64_t hp;
    int64_t mood;
} Enemy;

typedef struct {
    float x;
    float y;
    float vx;
    float vy;
    int64_t life;
    OptHandle target;
} Shot;

typedef struct {
    uint32_t gen;
    uint32_t row;
    uint32_t owner;
} chd_slot;

typedef struct {
    Enemy *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
    uint32_t low;
} EnemyPool;

typedef struct {
    Shot *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
    uint32_t low;
} ShotPool;

typedef struct {
    EnemyPool enemies;
    ShotPool shots;
    float player_x;
    float player_y;
    int64_t score;
    int64_t frame;
    uint32_t rng;
} World;

typedef struct {
    uint32_t tag;
    Enemy val;
} OptEnemy;

typedef struct {
    uint32_t tag;
    Shot val;
} OptShot;

typedef struct {
    uint8_t *base;
    int64_t place_size;
    int64_t count;
    uint32_t first_id;
} WorldSaves;

_Static_assert(sizeof(WorldSaves) == 32 && _Alignof(WorldSaves) == 8, "WorldSaves");

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static inline int64_t chk_f32_to_i64(float x) {
    float t = truncf(x);
    if (isnan(t) || t < -9223372036854775808.0f || t >= 9223372036854775808.0f) stop_now();
    return (int64_t)t;
}

static inline int64_t chk_rem_pos(int64_t a, int64_t b) {
    if (b == 0) stop_now();
    return a % b;
}

static inline int64_t wrap_add_i64(int64_t a, int64_t b) {
    return (int64_t)((uint64_t)a + (uint64_t)b);
}

static inline int64_t wrap_mul_i64(int64_t a, int64_t b) {
    return (int64_t)((uint64_t)a * (uint64_t)b);
}

static EnemyPool enemy_pool_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) stop_now();
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Enemy)) stop_now();
    if (chd_pool_count >= UINT32_MAX) stop_now();
    a->used = r + n * (int64_t)sizeof(Enemy);
    chd_pool_count += 1;
    EnemyPool p = {(Enemy *)(a->base + r), (chd_slot *)(a->base + s), 0, (uint32_t)n, chd_pool_count, SLOT_NONE, 0, 1};
    return p;
}

static ShotPool shot_pool_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) stop_now();
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Shot)) stop_now();
    if (chd_pool_count >= UINT32_MAX) stop_now();
    a->used = r + n * (int64_t)sizeof(Shot);
    chd_pool_count += 1;
    ShotPool p = {(Shot *)(a->base + r), (chd_slot *)(a->base + s), 0, (uint32_t)n, chd_pool_count, SLOT_NONE, 0, 1};
    return p;
}

static inline chd_handle enemy_insert(EnemyPool *p, Enemy v) {
    if (p->low == UINT32_MAX) stop_now();
    uint32_t s;
    if (p->free != SLOT_NONE) {
        s = p->free;
        uint32_t next = p->slots[s].row;
        p->free = (next == SLOT_NONE) ? SLOT_NONE : (next & ~SLOT_FREE_BIT);
    } else if (p->fresh < p->cap) {
        s = p->fresh;
        p->fresh += 1;
        p->slots[s].gen = 1;
    } else {
        stop_now();
    }
    if (p->slots[s].gen < p->low) p->slots[s].gen = p->low;
    uint32_t r = p->len;
    p->rows[r] = v;
    p->slots[s].row = r;
    p->slots[r].owner = s;
    p->len = r + 1;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline chd_handle shot_insert(ShotPool *p, Shot v) {
    if (p->low == UINT32_MAX) stop_now();
    uint32_t s;
    if (p->free != SLOT_NONE) {
        s = p->free;
        uint32_t next = p->slots[s].row;
        p->free = (next == SLOT_NONE) ? SLOT_NONE : (next & ~SLOT_FREE_BIT);
    } else if (p->fresh < p->cap) {
        s = p->fresh;
        p->fresh += 1;
        p->slots[s].gen = 1;
    } else {
        stop_now();
    }
    if (p->slots[s].gen < p->low) p->slots[s].gen = p->low;
    uint32_t r = p->len;
    p->rows[r] = v;
    p->slots[s].row = r;
    p->slots[r].owner = s;
    p->len = r + 1;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline OptEnemy enemy_get(const EnemyPool *p, chd_handle h) {
    OptEnemy out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    out.tag = 1;
    out.val = p->rows[e.row];
    return out;
}

static inline OptShot shot_get(const ShotPool *p, chd_handle h) {
    OptShot out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    out.tag = 1;
    out.val = p->rows[e.row];
    return out;
}

static inline OptEnemy enemy_remove(EnemyPool *p, chd_handle h) {
    OptEnemy out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    uint32_t r = e.row;
    uint32_t last = p->len - 1;
    out.tag = 1;
    out.val = p->rows[r];
    if (r != last) {
        p->rows[r] = p->rows[last];
        uint32_t moved_slot = p->slots[last].owner;
        p->slots[moved_slot].row = r;
        p->slots[r].owner = moved_slot;
    }
    p->len = last;
    uint32_t next_gen = e.gen + 1;
    p->slots[h.slot].gen = next_gen;
    if (next_gen == UINT32_MAX) {
        p->slots[h.slot].row = SLOT_NONE;
    } else {
        p->slots[h.slot].row = p->free | SLOT_FREE_BIT;
        p->free = h.slot;
    }
    return out;
}

static inline OptShot shot_remove(ShotPool *p, chd_handle h) {
    OptShot out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    uint32_t r = e.row;
    uint32_t last = p->len - 1;
    out.tag = 1;
    out.val = p->rows[r];
    if (r != last) {
        p->rows[r] = p->rows[last];
        uint32_t moved_slot = p->slots[last].owner;
        p->slots[moved_slot].row = r;
        p->slots[r].owner = moved_slot;
    }
    p->len = last;
    uint32_t next_gen = e.gen + 1;
    p->slots[h.slot].gen = next_gen;
    if (next_gen == UINT32_MAX) {
        p->slots[h.slot].row = SLOT_NONE;
    } else {
        p->slots[h.slot].row = p->free | SLOT_FREE_BIT;
        p->free = h.slot;
    }
    return out;
}

static inline chd_handle enemy_handle_at(const EnemyPool *p, int64_t i) {
    int64_t r = chk_idx(i, (int64_t)p->len);
    uint32_t s = p->slots[r].owner;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline chd_handle shot_handle_at(const ShotPool *p, int64_t i) {
    int64_t r = chk_idx(i, (int64_t)p->len);
    uint32_t s = p->slots[r].owner;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static WorldSaves world_alloc_saves(Arena *a, const World *w, int64_t n) {
    if (n < 0) stop_now();
    int64_t w_sz = align_up((int64_t)sizeof(World), 8);
    int64_t e_slots = align_up((int64_t)w->enemies.cap * (int64_t)sizeof(chd_slot), 8);
    int64_t e_rows = align_up((int64_t)w->enemies.cap * (int64_t)sizeof(Enemy), 8);
    int64_t s_slots = align_up((int64_t)w->shots.cap * (int64_t)sizeof(chd_slot), 8);
    int64_t s_rows = align_up((int64_t)w->shots.cap * (int64_t)sizeof(Shot), 8);
    int64_t place_size = w_sz + e_slots + e_rows + s_slots + s_rows;
    int64_t start = align_up(a->used, 8);
    if (start > a->cap || n > (a->cap - start) / place_size) stop_now();
    a->used = start + n * place_size;
    uint8_t *base = a->base + start;
    for (int64_t i = 0; i < n; i++) {
        uint8_t *place = base + i * place_size;
        uint32_t zero_id = 0;
        memcpy(place + offsetof(World, enemies) + offsetof(EnemyPool, id), &zero_id, sizeof(uint32_t));
    }
    WorldSaves s = {base, place_size, n, w->enemies.id};
    return s;
}

static inline void world_save(WorldSaves *s, int64_t i, const World *w) {
    if (i < 0 || i >= s->count) stop_now();
    if (w->enemies.id != s->first_id) stop_now();
    uint8_t *p = s->base + i * s->place_size;
    memcpy(p, w, sizeof(World));
    p += align_up((int64_t)sizeof(World), 8);
    if (w->enemies.fresh > 0) {
        memcpy(p, w->enemies.slots, (size_t)w->enemies.fresh * sizeof(chd_slot));
    }
    p += align_up((int64_t)w->enemies.cap * (int64_t)sizeof(chd_slot), 8);
    if (w->enemies.len > 0) {
        memcpy(p, w->enemies.rows, (size_t)w->enemies.len * sizeof(Enemy));
    }
    p += align_up((int64_t)w->enemies.cap * (int64_t)sizeof(Enemy), 8);
    if (w->shots.fresh > 0) {
        memcpy(p, w->shots.slots, (size_t)w->shots.fresh * sizeof(chd_slot));
    }
    p += align_up((int64_t)w->shots.cap * (int64_t)sizeof(chd_slot), 8);
    if (w->shots.len > 0) {
        memcpy(p, w->shots.rows, (size_t)w->shots.len * sizeof(Shot));
    }
}

static inline uint32_t pool_next_low(const chd_slot *slots, uint32_t fresh, uint32_t low) {
    for (uint32_t k = 0; k < fresh; k++) {
        uint32_t g = slots[k].gen;
        if ((slots[k].row & SLOT_FREE_BIT) == 0) {
            g += 1;
        }
        if (g > low) {
            low = g;
        }
    }
    return low;
}

static inline void world_restore(World *w, const WorldSaves *s, int64_t i) {
    if (i < 0 || i >= s->count) stop_now();
    if (w->enemies.id != s->first_id) stop_now();
    const uint8_t *p = s->base + i * s->place_size;
    World saved;
    memcpy(&saved, p, sizeof(World));
    if (saved.enemies.id == 0) stop_now();

    uint32_t e_low = pool_next_low(w->enemies.slots, w->enemies.fresh, w->enemies.low);
    uint32_t s_low = pool_next_low(w->shots.slots, w->shots.fresh, w->shots.low);

    w->player_x = saved.player_x;
    w->player_y = saved.player_y;
    w->score = saved.score;
    w->frame = saved.frame;
    w->rng = saved.rng;

    w->enemies.len = saved.enemies.len;
    w->enemies.free = saved.enemies.free;
    w->enemies.fresh = saved.enemies.fresh;
    w->enemies.low = e_low;

    w->shots.len = saved.shots.len;
    w->shots.free = saved.shots.free;
    w->shots.fresh = saved.shots.fresh;
    w->shots.low = s_low;

    p += align_up((int64_t)sizeof(World), 8);
    if (w->enemies.fresh > 0) {
        memcpy(w->enemies.slots, p, (size_t)w->enemies.fresh * sizeof(chd_slot));
    }
    p += align_up((int64_t)w->enemies.cap * (int64_t)sizeof(chd_slot), 8);
    if (w->enemies.len > 0) {
        memcpy(w->enemies.rows, p, (size_t)w->enemies.len * sizeof(Enemy));
    }
    p += align_up((int64_t)w->enemies.cap * (int64_t)sizeof(Enemy), 8);
    if (w->shots.fresh > 0) {
        memcpy(w->shots.slots, p, (size_t)w->shots.fresh * sizeof(chd_slot));
    }
    p += align_up((int64_t)w->shots.cap * (int64_t)sizeof(chd_slot), 8);
    if (w->shots.len > 0) {
        memcpy(w->shots.rows, p, (size_t)w->shots.len * sizeof(Shot));
    }
}

typedef struct {
    int64_t frame;
    chd_handle enemy;
    chd_handle shot;
} Abandoned;

static int64_t run_steps(World *world, WorldSaves *saves, int64_t steps, int64_t *kept, int64_t *ops, Abandoned *abandoned) {
    int64_t digest = 0;
    for (int64_t step = 0; step < steps; step++) {
        uint32_t r = world->rng;
        r = r ^ (r << 13);
        r = r ^ (r >> 17);
        r = r ^ (r << 5);
        world->rng = r;

        world->player_x += (float)((int64_t)(r & 7u) - 3) * 0.25f;
        if (world->player_x < 0.0f) {
            world->player_x += 160.0f;
        } else if (world->player_x >= 160.0f) {
            world->player_x -= 160.0f;
        }
        world->player_y += (float)((int64_t)((r >> 3) & 7u) - 3) * 0.25f;
        if (world->player_y < 0.0f) {
            world->player_y += 96.0f;
        } else if (world->player_y >= 96.0f) {
            world->player_y -= 96.0f;
        }
        world->score = chk_add_i64(world->score, 1);
        world->frame = chk_add_i64(world->frame, 1);

        int64_t en_len = (int64_t)world->enemies.len;
        if (en_len > 0) {
            for (int64_t k = 0; k < 8; k++) {
                int64_t idx = chk_rem_pos((int64_t)r + k * 7, en_len);
                float ex = world->enemies.rows[chk_idx(idx, (int64_t)world->enemies.len)].x +
                           world->enemies.rows[chk_idx(idx, (int64_t)world->enemies.len)].vx;
                if (ex < 0.0f) {
                    ex += 160.0f;
                } else if (ex >= 160.0f) {
                    ex -= 160.0f;
                }
                world->enemies.rows[chk_idx(idx, (int64_t)world->enemies.len)].x = ex;
                int64_t dhp = ((k & 1) == 0) ? 1 : -1;
                Enemy *ep = &world->enemies.rows[chk_idx(idx, (int64_t)world->enemies.len)];
                ep->hp = chk_add_i64(ep->hp, dhp);
                int64_t nm = chk_add_i64(world->enemies.rows[chk_idx(idx, (int64_t)world->enemies.len)].mood, 1) % 3;
                world->enemies.rows[chk_idx(idx, (int64_t)world->enemies.len)].mood = nm;
            }
        }

        int64_t sh_len = (int64_t)world->shots.len;
        if (sh_len > 0) {
            for (int64_t k = 0; k < 12; k++) {
                int64_t idx = chk_rem_pos((int64_t)(r >> 4) + k * 11, sh_len);
                OptHandle tgt = world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].target;
                if (tgt.tag == 1) {
                    OptEnemy res = enemy_get(&world->enemies, tgt.val);
                    if (res.tag == 1) {
                        float sx0 = world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].x;
                        world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].vx = (res.val.x > sx0) ? 0.25f : -0.25f;
                    } else {
                        Shot *sp = &world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)];
                        sp->life = chk_sub_i64(sp->life, 1);
                    }
                }
                float sx = world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].x +
                           world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].vx;
                if (sx < 0.0f) {
                    sx += 160.0f;
                } else if (sx >= 160.0f) {
                    sx -= 160.0f;
                }
                world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].x = sx;
                float sy = world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].y +
                           world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].vy;
                if (sy < 0.0f) {
                    sy += 96.0f;
                } else if (sy >= 96.0f) {
                    sy -= 96.0f;
                }
                world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)].y = sy;
                Shot *sp = &world->shots.rows[chk_idx(idx, (int64_t)world->shots.len)];
                sp->life = chk_sub_i64(sp->life, 1);
            }
        }

        for (int64_t k = 0; k < 1 + (int64_t)((r >> 18) & 1u); k++) {
            if (world->enemies.len <= 43) break;
            int64_t rem_idx = chk_rem_pos((int64_t)(r >> 8) + k * 5, (int64_t)world->enemies.len);
            chd_handle h = enemy_handle_at(&world->enemies, rem_idx);
            (void)enemy_remove(&world->enemies, h);
        }
        for (int64_t k = 0; k < 1 + (int64_t)((r >> 19) & 1u); k++) {
            if (world->enemies.len >= 52) break;
            Enemy e;
            e.x = (float)((int64_t)(r & 127u)) + 8.0f;
            e.y = (float)((int64_t)((r >> 7) & 63u)) + 8.0f;
            e.vx = ((r & 1u) == 0) ? 0.5f : -0.5f;
            e.vy = ((r & 2u) == 0) ? 0.25f : -0.25f;
            e.hp = 10 + (int64_t)((r >> 12) & 15u);
            e.mood = (int64_t)((r >> 16) & 3u);
            (void)enemy_insert(&world->enemies, e);
        }
        for (int64_t k = 0; k < 1 + (int64_t)((r >> 20) & 3u); k++) {
            if (world->shots.len <= 87) break;
            int64_t rem_idx = chk_rem_pos((int64_t)(r >> 10) + k * 5, (int64_t)world->shots.len);
            chd_handle h = shot_handle_at(&world->shots, rem_idx);
            (void)shot_remove(&world->shots, h);
        }
        for (int64_t k = 0; k < 1 + (int64_t)((r >> 22) & 3u); k++) {
            if (world->shots.len >= 104) break;
            OptHandle target;
            target.tag = 0;
            if ((int64_t)world->enemies.len > 0 && ((r >> (uint32_t)k) & 3u) != 0) {
                int64_t ti = chk_rem_pos((int64_t)(r >> 6) + k, (int64_t)world->enemies.len);
                target.tag = 1;
                target.val = enemy_handle_at(&world->enemies, ti);
            }
            Shot s;
            s.x = world->player_x;
            s.y = world->player_y;
            s.vx = (((r >> 2) & 1u) == 0) ? 1.0f : -1.0f;
            s.vy = (((r >> 3) & 1u) == 0) ? 0.5f : -0.5f;
            s.life = 40 + (int64_t)((r >> 14) & 31u);
            s.target = target;
            (void)shot_insert(&world->shots, s);
        }

        world_save(saves, world->frame % MAX_PLACES, world);
        if (*kept < MAX_PLACES) {
            *kept = chk_add_i64(*kept, 1);
        }

        *ops = chk_add_i64(*ops, 1);
        int rewinding = (*ops % 16) == 0 && *kept >= 4;
        if (rewinding) {
            int64_t back = (*kept >= 45) ? (5 + (*ops / 16) % 35) : 3;
            int64_t place = chk_sub_i64(world->frame, back) % MAX_PLACES;
            chd_handle enemy = enemy_handle_at(&world->enemies, 0);
            chd_handle shot = shot_handle_at(&world->shots, 0);
            *abandoned = (Abandoned){
                world->frame,
                enemy_handle_at(&world->enemies, (int64_t)world->enemies.len - 1),
                shot_handle_at(&world->shots, (int64_t)world->shots.len - 1),
            };
            world_restore(world, saves, place);
            *kept = chk_sub_i64(*kept, back);

            digest = wrap_add_i64(wrap_mul_i64(digest, 131), world->frame);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), world->score);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), (int64_t)world->rng);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), chk_f32_to_i64(world->player_x * 4.0f));
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), chk_f32_to_i64(world->player_y * 4.0f));
            OptEnemy e_seen = enemy_get(&world->enemies, enemy);
            OptShot s_seen = shot_get(&world->shots, shot);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), e_seen.tag == 1 ? e_seen.val.hp : -1);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), s_seen.tag == 1 ? s_seen.val.life : -1);
            for (int64_t i = 0; i < (int64_t)world->enemies.len; i++) {
                Enemy e = world->enemies.rows[chk_idx(i, (int64_t)world->enemies.len)];
                int64_t v = chk_f32_to_i64(e.x * 4.0f);
                v = wrap_add_i64(wrap_mul_i64(v, 3), chk_f32_to_i64(e.y * 4.0f));
                v = wrap_add_i64(wrap_mul_i64(v, 5), chk_f32_to_i64(e.vx * 4.0f));
                v = wrap_add_i64(wrap_mul_i64(v, 7), chk_f32_to_i64(e.vy * 4.0f));
                v = wrap_add_i64(wrap_mul_i64(v, 11), e.hp);
                v = wrap_add_i64(wrap_mul_i64(v, 13), e.mood);
                digest = wrap_add_i64(wrap_mul_i64(digest, 131), v);
            }
            for (int64_t i = 0; i < (int64_t)world->shots.len; i++) {
                Shot s = world->shots.rows[chk_idx(i, (int64_t)world->shots.len)];
                int64_t thp = -1;
                if (s.target.tag == 1) {
                    OptEnemy res = enemy_get(&world->enemies, s.target.val);
                    if (res.tag == 1) {
                        thp = res.val.hp;
                    }
                }
                int64_t v = chk_f32_to_i64(s.x * 4.0f);
                v = wrap_add_i64(wrap_mul_i64(v, 3), chk_f32_to_i64(s.y * 4.0f));
                v = wrap_add_i64(wrap_mul_i64(v, 5), chk_f32_to_i64(s.vx * 4.0f));
                v = wrap_add_i64(wrap_mul_i64(v, 7), chk_f32_to_i64(s.vy * 4.0f));
                v = wrap_add_i64(wrap_mul_i64(v, 11), s.life);
                v = wrap_add_i64(wrap_mul_i64(v, 17), thp);
                digest = wrap_add_i64(wrap_mul_i64(digest, 131), v);
            }
        }
        // Probe the discarded handles immediately and again on replay.
        if (rewinding || world->frame == abandoned->frame) {
            OptEnemy e_seen = enemy_get(&world->enemies, abandoned->enemy);
            OptShot s_seen = shot_get(&world->shots, abandoned->shot);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), e_seen.tag == 1 ? e_seen.val.hp : -1);
            digest = wrap_add_i64(wrap_mul_i64(digest, 131), s_seen.tag == 1 ? s_seen.val.life : -1);
        }
    }
    return digest;
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t cap_bytes = 655360;
    if (cap_bytes < 0 || cap_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
    uint8_t *buf = (uint8_t *)malloc((size_t)cap_bytes);
    if (buf == NULL) _Exit(104);
    chd_open += cap_bytes;
    Arena mem = {buf, cap_bytes, 0};

    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    int64_t total = 0;

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    World world;
    world.enemies = enemy_pool_alloc(&mem, MAX_ENEMIES);
    world.shots = shot_pool_alloc(&mem, MAX_SHOTS);
    world.player_x = 80.0f + (float)bias;
    world.player_y = 48.0f + (float)bias;
    world.score = bias;
    world.frame = 0;
    world.rng = (uint32_t)(2463534242LL + bias);

    WorldSaves saves = world_alloc_saves(&mem, &world, MAX_PLACES);
    for (int64_t i = 0; i < 48; i++) {
        Enemy e;
        e.x = (float)((i * 7) % 140 + 8 + bias);
        e.y = (float)((i * 5) % 80 + 8 + bias);
        e.vx = ((i & 1) == 0) ? 0.5f : -0.5f;
        e.vy = ((i & 2) == 0) ? 0.25f : -0.25f;
        e.hp = 10 + (i % 15) + bias;
        e.mood = i % 3;
        (void)enemy_insert(&world.enemies, e);
    }
    for (int64_t i = 0; i < 96; i++) {
        OptHandle target;
        target.tag = 0;
        if (i % 5 != 0) {
            target.tag = 1;
            target.val = enemy_handle_at(&world.enemies, i % 48);
        }
        Shot s;
        s.x = (float)((i * 11) % 140 + 8 + bias);
        s.y = (float)((i * 9) % 80 + 8 + bias);
        s.vx = ((i & 1) == 0) ? 1.0f : -1.0f;
        s.vy = ((i & 2) == 0) ? 0.5f : -0.5f;
        s.life = 30 + (i % 25) + bias;
        s.target = target;
        (void)shot_insert(&world.shots, s);
    }

    int64_t kept = 0;
    int64_t ops = 0;
    Abandoned abandoned = {-1, enemy_handle_at(&world.enemies, 0), shot_handle_at(&world.shots, 0)};
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        if (chd_used + COST_RUN_STEPS > CHD_BUDGET) stop_now();
        chd_used += COST_RUN_STEPS;
        int64_t d = run_steps(&world, &saves, COUNT, &kept, &ops, &abandoned);
        chd_used -= COST_RUN_STEPS;
        int64_t t1 = clock_ns();
        total = wrap_add_i64(wrap_mul_i64(total, 131), d);
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    total = wrap_add_i64(wrap_mul_i64(total, 131), world.frame);
    total = wrap_add_i64(wrap_mul_i64(total, 131), world.score);
    total = wrap_add_i64(wrap_mul_i64(total, 131), (int64_t)world.rng);
    for (int64_t i = 0; i < (int64_t)world.enemies.len; i++) {
        Enemy e = world.enemies.rows[chk_idx(i, (int64_t)world.enemies.len)];
        int64_t v = chk_add_i64(
            chk_add_i64(
                chk_add_i64(chk_f32_to_i64(e.x * 4.0f), chk_mul_i64(chk_f32_to_i64(e.y * 4.0f), 3)),
                chk_mul_i64(e.hp, 11)),
            chk_mul_i64(e.mood, 13));
        total = wrap_add_i64(wrap_mul_i64(total, 131), v);
    }
    for (int64_t i = 0; i < (int64_t)world.shots.len; i++) {
        Shot s = world.shots.rows[chk_idx(i, (int64_t)world.shots.len)];
        int64_t thp = -1;
        if (s.target.tag == 1) {
            OptEnemy res = enemy_get(&world.enemies, s.target.val);
            if (res.tag == 1) {
                thp = res.val.hp;
            }
        }
        int64_t v = chk_add_i64(
            chk_add_i64(
                chk_add_i64(chk_f32_to_i64(s.x * 4.0f), chk_mul_i64(chk_f32_to_i64(s.y * 4.0f), 3)),
                chk_mul_i64(s.life, 11)),
            chk_mul_i64(thp, 17));
        total = wrap_add_i64(wrap_mul_i64(total, 131), v);
    }

    chd_open -= cap_bytes;
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
