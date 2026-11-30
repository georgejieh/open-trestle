#include "bytes.h"
#include "cache.h"

int cache_key_matches(const struct cache_entry *entry, const unsigned char *key, size_t len)
{
    return entry->key_len == len && bytes_equal(entry->key, key, len);
}
