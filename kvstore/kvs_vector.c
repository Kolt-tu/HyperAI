#define _GNU_SOURCE
#include "kvstore.h"
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#if defined(__AVX2__) && defined(__FMA__)
#include <immintrin.h>
#endif

#define KVS_VEC_MAGIC      "F32\0"
#define KVS_VEC_MAGIC_LEN  4
#define KVS_VEC_MAX_DIM    8192
#define HT_EMPTY           SIZE_MAX
#define HT_TOMB            (SIZE_MAX - 1)

/* 连续平坦 32 字节对齐向量内存池 + O(1) 开放寻址哈希索引 */
typedef struct {
    float  *data;        /* 平坦向量数组：[cap * dim]，第 i 条位于 data + i * dim */
    char  **keys;        /* 平行 Key 数组 */
    int     dim;         /* 向量维度（当前固定 512，按首批写入自适应） */
    size_t  count;       /* 当前活跃向量条数 */
    size_t  cap;         /* 已分配槽位容量 */

    size_t *ht_slots;    /* 开放寻址哈希表：槽位存放 vectors 下标 / HT_EMPTY / HT_TOMB */
    size_t  ht_cap;      /* 哈希表容量（2 的幂） */
    size_t  ht_occupied; /* 活跃条目 + 墓碑总数（用于触发 rehash 清理墓碑） */
} kvs_vec_store_t;

static kvs_vec_store_t g_vec_store = {0};

static inline uint64_t vec_hash_key(const char *key) {
    uint64_t h = 14695981039346656037ULL;
    for (const unsigned char *p = (const unsigned char *)key; *p; p++) {
        h ^= (uint64_t)(*p);
        h *= 1099511628211ULL;
    }
    return h;
}

static void *alloc_aligned32(size_t bytes) {
    if (bytes == 0) return NULL;
    void *ptr = NULL;
    if (posix_memalign(&ptr, 32, bytes) != 0) return NULL;
    return ptr;
}

static int ht_rehash(size_t new_cap) {
    size_t *ns = (size_t *)malloc(new_cap * sizeof(size_t));
    if (!ns) return -1;
    for (size_t i = 0; i < new_cap; i++) ns[i] = HT_EMPTY;

    size_t mask = new_cap - 1;
    for (size_t idx = 0; idx < g_vec_store.count; idx++) {
        size_t pos = (size_t)vec_hash_key(g_vec_store.keys[idx]) & mask;
        while (ns[pos] != HT_EMPTY) {
            pos = (pos + 1) & mask;
        }
        ns[pos] = idx;
    }
    free(g_vec_store.ht_slots);
    g_vec_store.ht_slots    = ns;
    g_vec_store.ht_cap      = new_cap;
    g_vec_store.ht_occupied = g_vec_store.count;
    return 0;
}

/* 查找 key 对应的向量下标与哈希槽位置；找到返回 1，未找到返回 0 */
static int ht_find(const char *key, size_t *out_idx, size_t *out_slot) {
    if (!g_vec_store.ht_slots || g_vec_store.ht_cap == 0) return 0;
    size_t mask = g_vec_store.ht_cap - 1;
    size_t pos = (size_t)vec_hash_key(key) & mask;
    for (size_t step = 0; step < g_vec_store.ht_cap; step++) {
        size_t v = g_vec_store.ht_slots[pos];
        if (v == HT_EMPTY) return 0;
        if (v != HT_TOMB && strcmp(g_vec_store.keys[v], key) == 0) {
            if (out_idx)  *out_idx  = v;
            if (out_slot) *out_slot = pos;
            return 1;
        }
        pos = (pos + 1) & mask;
    }
    return 0;
}

static int ht_insert(size_t idx) {
    if (g_vec_store.ht_cap == 0) {
        if (ht_rehash(256) != 0) return -1;
    } else if ((g_vec_store.ht_occupied + 1) * 10 >= g_vec_store.ht_cap * 7) {
        size_t target_cap = (g_vec_store.count * 4 >= g_vec_store.ht_cap)
                            ? g_vec_store.ht_cap * 2
                            : g_vec_store.ht_cap;
        if (ht_rehash(target_cap) != 0) return -1;
    }

    const char *key = g_vec_store.keys[idx];
    size_t mask = g_vec_store.ht_cap - 1;
    size_t pos = (size_t)vec_hash_key(key) & mask;
    size_t first_tomb = HT_EMPTY;
    for (size_t step = 0; step < g_vec_store.ht_cap; step++) {
        size_t v = g_vec_store.ht_slots[pos];
        if (v == HT_EMPTY) {
            size_t dst = (first_tomb != HT_EMPTY) ? first_tomb : pos;
            if (dst == pos) g_vec_store.ht_occupied++;
            g_vec_store.ht_slots[dst] = idx;
            return 0;
        }
        if (v == HT_TOMB && first_tomb == HT_EMPTY) {
            first_tomb = pos;
        }
        pos = (pos + 1) & mask;
    }
    return -1;
}

void kvs_vector_init(void) {
    memset(&g_vec_store, 0, sizeof(g_vec_store));
}

void kvs_vector_destroy(void) {
    if (g_vec_store.keys) {
        for (size_t i = 0; i < g_vec_store.count; i++) {
            free(g_vec_store.keys[i]);
        }
        free(g_vec_store.keys);
    }
    free(g_vec_store.data);
    free(g_vec_store.ht_slots);
    memset(&g_vec_store, 0, sizeof(g_vec_store));
}

size_t kvs_vector_count(void) {
    return g_vec_store.count;
}

static void l2_normalize(float *arr, int n) {
    double sum_sq = 0.0;
    for (int i = 0; i < n; i++) {
        sum_sq += (double)arr[i] * (double)arr[i];
    }
    if (sum_sq > 1e-12) {
        float inv_norm = (float)(1.0 / sqrt(sum_sq));
        for (int i = 0; i < n; i++) {
            arr[i] *= inv_norm;
        }
    }
}

/* 解析二进制 "F32\0" 向量或兼容历史 CSV 浮点字符串，优先复用调用方栈缓冲避免 malloc */
static int parse_vector_buf(const char *data, int len, float *stack_buf, int stack_cap,
                            float **out_vec, int *out_dim, int *need_free) {
    if (!data || !out_vec || !out_dim || !need_free) return -1;
    if (len < 0) len = (int)strlen(data);
    if (len == 0) return -1;

    *need_free = 0;

    /* 快速路径 1：RESP2 二进制安全 "F32\0" + 小端 float32 字节流，彻底免除 strtof 开销 */
    if (len >= KVS_VEC_MAGIC_LEN + (int)sizeof(float) &&
        memcmp(data, KVS_VEC_MAGIC, KVS_VEC_MAGIC_LEN) == 0 &&
        ((len - KVS_VEC_MAGIC_LEN) & 3) == 0) {
        int dim = (len - KVS_VEC_MAGIC_LEN) / (int)sizeof(float);
        if (dim <= 0 || dim > KVS_VEC_MAX_DIM) return -1;

        float *arr = NULL;
        if (stack_buf && dim <= stack_cap) {
            arr = stack_buf;
        } else {
            arr = (float *)malloc((size_t)dim * sizeof(float));
            if (!arr) return -1;
            *need_free = 1;
        }
        memcpy(arr, data + KVS_VEC_MAGIC_LEN, (size_t)dim * sizeof(float));
        l2_normalize(arr, dim);
        *out_vec = arr;
        *out_dim = dim;
        return 0;
    }

    /* 兼容路径 2：文本 CSV 格式（用于 redis-cli 手工调试、历史 journal.aof 回放与基准脚本） */
    int cap = (stack_buf && stack_cap >= 512) ? stack_cap : 512;
    float *arr = (stack_buf && cap == stack_cap)
                 ? stack_buf
                 : (float *)malloc((size_t)cap * sizeof(float));
    if (!arr) return -1;
    int owns_heap = (arr != stack_buf);

    int n = 0;
    const char *p = data;
    const char *end_buf = data + len;
    while (p < end_buf && *p) {
        while (p < end_buf && (*p == ' ' || *p == '\t' || *p == ',')) p++;
        if (p >= end_buf || !*p) break;
        char *end = NULL;
        float val = strtof(p, &end);
        if (end == p) {
            if (owns_heap) free(arr);
            return -1;
        }
        if (n >= cap) {
            int new_cap = cap * 2;
            if (new_cap > KVS_VEC_MAX_DIM) {
                if (owns_heap) free(arr);
                return -1;
            }
            float *tmp;
            if (owns_heap) {
                tmp = (float *)realloc(arr, (size_t)new_cap * sizeof(float));
            } else {
                tmp = (float *)malloc((size_t)new_cap * sizeof(float));
                if (tmp) memcpy(tmp, arr, (size_t)n * sizeof(float));
            }
            if (!tmp) {
                if (owns_heap) free(arr);
                return -1;
            }
            arr = tmp;
            cap = new_cap;
            owns_heap = 1;
        }
        arr[n++] = val;
        p = end;
        while (p < end_buf && (*p == ' ' || *p == '\t')) p++;
        if (p < end_buf && *p == ',') p++;
    }

    if (n <= 0) {
        if (owns_heap) free(arr);
        return -1;
    }
    l2_normalize(arr, n);
    *out_vec   = arr;
    *out_dim   = n;
    *need_free = owns_heap;
    return 0;
}

static inline float vec_dot(const float *a, const float *b, int dim) {
#if defined(__AVX2__) && defined(__FMA__)
    __m256 sum0 = _mm256_setzero_ps();
    __m256 sum1 = _mm256_setzero_ps();
    int j = 0;
    for (; j + 16 <= dim; j += 16) {
        __m256 va0 = _mm256_loadu_ps(a + j);
        __m256 vb0 = _mm256_loadu_ps(b + j);
        __m256 va1 = _mm256_loadu_ps(a + j + 8);
        __m256 vb1 = _mm256_loadu_ps(b + j + 8);
        sum0 = _mm256_fmadd_ps(va0, vb0, sum0);
        sum1 = _mm256_fmadd_ps(va1, vb1, sum1);
    }
    sum0 = _mm256_add_ps(sum0, sum1);
    for (; j + 8 <= dim; j += 8) {
        __m256 va = _mm256_loadu_ps(a + j);
        __m256 vb = _mm256_loadu_ps(b + j);
        sum0 = _mm256_fmadd_ps(va, vb, sum0);
    }
    __m128 hi = _mm256_extractf128_ps(sum0, 1);
    __m128 lo = _mm256_castps256_ps128(sum0);
    __m128 s128 = _mm_add_ps(lo, hi);
    __m128 shuf = _mm_movehdup_ps(s128);
    __m128 sums = _mm_add_ps(s128, shuf);
    shuf = _mm_movehl_ps(shuf, sums);
    sums = _mm_add_ss(sums, shuf);
    float dot = _mm_cvtss_f32(sums);
    for (; j < dim; j++) {
        dot += a[j] * b[j];
    }
    return dot;
#else
    float s0 = 0.0f, s1 = 0.0f, s2 = 0.0f, s3 = 0.0f;
    int j = 0;
    for (; j + 4 <= dim; j += 4) {
        s0 += a[j] * b[j];
        s1 += a[j + 1] * b[j + 1];
        s2 += a[j + 2] * b[j + 2];
        s3 += a[j + 3] * b[j + 3];
    }
    float dot = (s0 + s1) + (s2 + s3);
    for (; j < dim; j++) {
        dot += a[j] * b[j];
    }
    return dot;
#endif
}

int kvs_vector_upsert(const char *key, const char *data, int len) {
    if (!key || !key[0] || !data) return -1;

    float sbuf[1024];
    float *vec = NULL;
    int dim = 0;
    int need_free = 0;
    if (parse_vector_buf(data, len, sbuf, 1024, &vec, &dim, &need_free) != 0) return -1;

    if (g_vec_store.count == 0) {
        if (g_vec_store.dim != dim) {
            free(g_vec_store.data);
            g_vec_store.data = NULL;
            g_vec_store.cap  = 0;
            g_vec_store.dim  = dim;
        }
    } else if (g_vec_store.dim != dim) {
        if (need_free) free(vec);
        return -1;
    }

    size_t hit_idx = 0;
    if (ht_find(key, &hit_idx, NULL)) {
        memcpy(g_vec_store.data + hit_idx * (size_t)dim, vec, (size_t)dim * sizeof(float));
        if (need_free) free(vec);
        return 0;
    }

    if (g_vec_store.count >= g_vec_store.cap) {
        size_t new_cap = (g_vec_store.cap == 0) ? 256 : g_vec_store.cap * 2;
        char **new_keys = (char **)realloc(g_vec_store.keys, new_cap * sizeof(char *));
        if (!new_keys) {
            if (need_free) free(vec);
            return -1;
        }
        g_vec_store.keys = new_keys;

        float *new_data = (float *)alloc_aligned32(new_cap * (size_t)dim * sizeof(float));
        if (!new_data) {
            if (need_free) free(vec);
            return -1;
        }
        if (g_vec_store.data && g_vec_store.count > 0) {
            memcpy(new_data, g_vec_store.data, g_vec_store.count * (size_t)dim * sizeof(float));
        }
        free(g_vec_store.data);
        g_vec_store.data = new_data;
        g_vec_store.cap  = new_cap;
    }

    char *kcopy = strdup(key);
    if (!kcopy) {
        if (need_free) free(vec);
        return -1;
    }
    size_t idx = g_vec_store.count;
    g_vec_store.keys[idx] = kcopy;
    memcpy(g_vec_store.data + idx * (size_t)dim, vec, (size_t)dim * sizeof(float));
    if (ht_insert(idx) != 0) {
        free(kcopy);
        if (need_free) free(vec);
        return -1;
    }
    g_vec_store.count++;
    if (need_free) free(vec);
    return 0;
}

int kvs_vector_del(const char *key) {
    if (!key || !key[0] || g_vec_store.count == 0) return 0;

    size_t idx = 0, slot = 0;
    if (!ht_find(key, &idx, &slot)) return 0;

    free(g_vec_store.keys[idx]);
    g_vec_store.ht_slots[slot] = HT_TOMB;

    size_t last = g_vec_store.count - 1;
    if (idx < last) {
        char *moved_key = g_vec_store.keys[last];
        g_vec_store.keys[idx] = moved_key;
        size_t stride = (size_t)g_vec_store.dim;
        memcpy(g_vec_store.data + idx * stride, g_vec_store.data + last * stride, stride * sizeof(float));

        size_t moved_slot = 0;
        if (ht_find(moved_key, NULL, &moved_slot)) {
            g_vec_store.ht_slots[moved_slot] = idx;
        }
    }
    g_vec_store.count--;
    return 1;
}

/* 连续平坦内存 + 8 路 AVX2/FMA SIMD 余弦相似度 Top-K 检索 */
int kvs_vector_search(const char *data, int len, int topk, float min_score, kvs_vec_match_t *out, int max_out) {
    if (!data || topk <= 0 || !out || max_out <= 0) return 0;
    if (topk > max_out) topk = max_out;
    if (g_vec_store.count == 0) return 0;

    float qbuf[1024];
    float *qvec = NULL;
    int qdim = 0;
    int need_free = 0;
    if (parse_vector_buf(data, len, qbuf, 1024, &qvec, &qdim, &need_free) != 0) return -1;

    if (qdim != g_vec_store.dim) {
        if (need_free) free(qvec);
        return 0;
    }

    int found = 0;
    const float *base = g_vec_store.data;
    const size_t stride = (size_t)qdim;
    const size_t n = g_vec_store.count;

    for (size_t i = 0; i < n; i++) {
        const float *v = base + i * stride;
        float dot = vec_dot(qvec, v, qdim);
        if (dot < min_score) continue;

        /* 维护按 score 降序排列的 Top-K 数组 */
        if (found < topk) {
            int pos = found++;
            while (pos > 0 && out[pos - 1].score < dot) {
                out[pos] = out[pos - 1];
                pos--;
            }
            out[pos].key   = g_vec_store.keys[i];
            out[pos].score = dot;
        } else if (dot > out[topk - 1].score) {
            int pos = topk - 1;
            while (pos > 0 && out[pos - 1].score < dot) {
                out[pos] = out[pos - 1];
                pos--;
            }
            out[pos].key   = g_vec_store.keys[i];
            out[pos].score = dot;
        }
    }

    if (need_free) free(qvec);
    return found;
}

void kvs_vector_foreach(kvs_visit_fn fn, void *arg) {
    if (!fn || g_vec_store.count == 0 || g_vec_store.dim <= 0) return;
    int dim = g_vec_store.dim;
    size_t cap = (size_t)dim * 16 + 16;
    char *csv = (char *)malloc(cap);
    if (!csv) return;

    for (size_t i = 0; i < g_vec_store.count; i++) {
        const float *v = g_vec_store.data + i * (size_t)dim;
        if (!g_vec_store.keys[i]) continue;

        size_t pos = 0;
        for (int j = 0; j < dim && pos + 20 < cap; j++) {
            int n = snprintf(csv + pos, cap - pos, (j == 0) ? "%.5f" : ",%.5f", v[j]);
            if (n > 0) pos += (size_t)n;
        }
        csv[pos] = '\0';
        fn("VSET", g_vec_store.keys[i], csv, arg);
    }
    free(csv);
}
