#ifndef BYTES_H
#define BYTES_H

#include <stddef.h>

/* Returns 1 when the first n bytes of a and b are equal, otherwise 0. */
int bytes_equal(const unsigned char *a, const unsigned char *b, size_t n);

#endif
