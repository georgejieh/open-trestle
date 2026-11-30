#ifndef WEBHOOK_H
#define WEBHOOK_H

#define WEBHOOK_SIG_LEN 32

/* Returns 1 when received matches the expected signature, otherwise 0. */
int webhook_verify(const unsigned char *expected, const unsigned char *received);

#endif
