#include <stdio.h>
#include "text.h"

int greet(char *out, size_t size, const char *name) {
    return snprintf(out, size, "Hello, %s", clean(name));
}

int farewell(char *out, size_t size, const char *name) {
    return snprintf(out, size, "Goodbye, %s", clean(name));
}
