#include "kvstore.h"
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    char  *key;
    int    dim;
    float *vec; /* L2 归一化后的单位向量，余弦相似度直接等价于点积 */
} kvs_vec_entry_t;

typedef struct {
    kvs_vec_entry_t *items;
    size_t           count;
    size_t           cap;
} kvs_vec_store_t;

static kvs_vec_store_t g_vec_store = {0};

void kvs_vector_init(void) {
    g_vec_store.items = NULL;
    g_vec_store.count = 0;
    g_vec_store.cap   = 0;
}

void kvs_vector_destroy(void) {
    if (g_vec_store.items) {
        for (size_t i = 0; i < g_vec_store.count; i++) {
            free(g_vec_store.items[i].key);
            free(g_vec_store.items[i].vec);
        }
        free(g_vec_store.items);
    }
    g_vec_store.items = NULL;
    g_vec_store.count = 0;
    g_vec_store.cap   = 0;
}

size_t kvs_vector_count(void) {
    return g_vec_store.count;
}

/* 解析逗号分隔浮点字符串（如 "0.123,-0.456,..."）并执行 L2 归一化 */
int kvs_vector_parse_csv(const char *csv, float **out_vec, int *out_dim) {
    if (!csv || !csv[0] || !out_vec || !out_dim) return -1;

    int cap = 512;
    float *arr = (float *)malloc((size_t)cap * sizeof(float));
    if (!arr) return -1;

    int n = 0;
    const char *p = csv;
    while (*p) {
        while (*p == ' ' || *p == '\t' || *p == ',') p++;
        if (!*p) break;
        char *end = NULL;
        float val = strtof(p, &end);
        if (end == p) {
            free(arr);
            return -1;
        }
        if (n >= cap) {
            int new_cap = cap * 2;
            if (new_cap > 8192) {
                free(arr);
                return -1;
            }
            float *tmp = (float *)realloc(arr, (size_t)new_cap * sizeof(float));
            if (!tmp) {
                free(arr);
                return -1;
            }
            arr = tmp;
            cap = new_cap;
        }
        arr[n++] = val;
        p = end;
        while (*p == ' ' || *p == '\t') p++;
        if (*p == ',') p++;
    }

    if (n <= 0) {
        free(arr);
        return -1;
    }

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

    *out_vec = arr;
    *out_dim = n;
    return 0;
}

int kvs_vector_upsert(const char *key, const char *csv) {
    if (!key || !key[0] || !csv) return -1;

    float *vec = NULL;
    int dim = 0;
    if (kvs_vector_parse_csv(csv, &vec, &dim) != 0) return -1;

    /* 若 key 已存在则原地更新 */
    for (size_t i = 0; i < g_vec_store.count; i++) {
        if (strcmp(g_vec_store.items[i].key, key) == 0) {
            free(g_vec_store.items[i].vec);
            g_vec_store.items[i].vec = vec;
            g_vec_store.items[i].dim = dim;
            return 0;
        }
    }

    if (g_vec_store.count >= g_vec_store.cap) {
        size_t new_cap = (g_vec_store.cap == 0) ? 256 : g_vec_store.cap * 2;
        kvs_vec_entry_t *tmp = (kvs_vec_entry_t *)realloc(g_vec_store.items, new_cap * sizeof(kvs_vec_entry_t));
        if (!tmp) {
            free(vec);
            return -1;
        }
        g_vec_store.items = tmp;
        g_vec_store.cap   = new_cap;
    }

    char *kcopy = strdup(key);
    if (!kcopy) {
        free(vec);
        return -1;
    }
    g_vec_store.items[g_vec_store.count].key = kcopy;
    g_vec_store.items[g_vec_store.count].dim = dim;
    g_vec_store.items[g_vec_store.count].vec = vec;
    g_vec_store.count++;
    return 0;
}

int kvs_vector_del(const char *key) {
    if (!key) return 0;
    for (size_t i = 0; i < g_vec_store.count; i++) {
        if (strcmp(g_vec_store.items[i].key, key) == 0) {
            free(g_vec_store.items[i].key);
            free(g_vec_store.items[i].vec);
            g_vec_store.count--;
            if (i < g_vec_store.count) {
                g_vec_store.items[i] = g_vec_store.items[g_vec_store.count];
            }
            return 1;
        }
    }
    return 0;
}

/* 暴力 SIMD 友好余弦相似度 Top-K 检索（-O3 自动向量化，万级 512 维向量亚毫秒级） */
int kvs_vector_search(const char *csv, int topk, float min_score, kvs_vec_match_t *out, int max_out) {
    if (!csv || topk <= 0 || !out || max_out <= 0) return 0;
    if (topk > max_out) topk = max_out;
    if (g_vec_store.count == 0) return 0;

    float *qvec = NULL;
    int qdim = 0;
    if (kvs_vector_parse_csv(csv, &qvec, &qdim) != 0) return -1;

    int found = 0;
    for (size_t i = 0; i < g_vec_store.count; i++) {
        if (g_vec_store.items[i].dim != qdim) continue;
        const float *v = g_vec_store.items[i].vec;
        float dot = 0.0f;
        for (int j = 0; j < qdim; j++) {
            dot += qvec[j] * v[j];
        }
        if (dot < min_score) continue;

        /* 维护按 score 降序排列的 Top-K 数组 */
        if (found < topk) {
            int pos = found++;
            while (pos > 0 && out[pos - 1].score < dot) {
                out[pos] = out[pos - 1];
                pos--;
            }
            out[pos].key   = g_vec_store.items[i].key;
            out[pos].score = dot;
        } else if (dot > out[topk - 1].score) {
            int pos = topk - 1;
            while (pos > 0 && out[pos - 1].score < dot) {
                out[pos] = out[pos - 1];
                pos--;
            }
            out[pos].key   = g_vec_store.items[i].key;
            out[pos].score = dot;
        }
    }

    free(qvec);
    return found;
}

void kvs_vector_foreach(kvs_visit_fn fn, void *arg) {
    if (!fn) return;
    for (size_t i = 0; i < g_vec_store.count; i++) {
        int dim = g_vec_store.items[i].dim;
        const float *v = g_vec_store.items[i].vec;
        if (!g_vec_store.items[i].key || !v || dim <= 0) continue;

        size_t cap = (size_t)dim * 16 + 16;
        char *csv = (char *)malloc(cap);
        if (!csv) continue;

        size_t pos = 0;
        for (int j = 0; j < dim && pos + 20 < cap; j++) {
            int n = snprintf(csv + pos, cap - pos, (j == 0) ? "%.5f" : ",%.5f", v[j]);
            if (n > 0) pos += (size_t)n;
        }
        csv[pos] = '\0';
        fn("VSET", g_vec_store.items[i].key, csv, arg);
        free(csv);
    }
}
