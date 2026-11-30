#include <ctype.h>
#include <stdio.h>
#include "text.h"

int greet(char *out, size_t size, const char *name, int excited) {
    return snprintf(out, size, "Hello, %s%s", clean(name), excited ? "!" : "");
}

int shout(char *out, size_t size, const char *name) {
    int written = snprintf(out, size, "%s", clean(name));
    for (char *p = out; *p != '\0'; p++) {
        *p = (char)toupper((unsigned char)*p);
    }
    return written;
}
