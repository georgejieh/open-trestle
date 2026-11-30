#ifndef CACHE_H
#define CACHE_H

#include <stddef.h>

struct cache_entry {
    unsigned char key[64];
    size_t key_len;
};

/* Returns 1 when the entry's key is the len bytes at key, otherwise 0. */
int cache_key_matches(const struct cache_entry *entry, const unsigned char *key, size_t len);

#endif
