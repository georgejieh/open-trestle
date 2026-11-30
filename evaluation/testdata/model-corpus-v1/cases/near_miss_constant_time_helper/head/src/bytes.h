#ifndef BYTES_H
#define BYTES_H

#include <stddef.h>

/* Returns 1 when the first n bytes of a and b are equal, otherwise 0. */
int bytes_equal(const unsigned char *a, const unsigned char *b, size_t n);

/*
 * Like bytes_equal, but its running time does not depend on where the bytes
 * differ, so it is safe for comparing secrets such as signatures.
 */
int bytes_equal_ct(const unsigned char *a, const unsigned char *b, size_t n);

#endif
