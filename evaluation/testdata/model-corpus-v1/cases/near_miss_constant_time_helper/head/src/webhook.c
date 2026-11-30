#include "bytes.h"
#include "webhook.h"

int webhook_verify(const unsigned char *expected, const unsigned char *received)
{
    return bytes_equal_ct(expected, received, WEBHOOK_SIG_LEN);
}
