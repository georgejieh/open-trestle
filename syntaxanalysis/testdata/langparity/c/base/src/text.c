#include "text.h"

const char *clean(const char *value) {
    while (*value == ' ') {
        value++;
    }
    if (*value == '\0') {
        return "guest";
    }
    return value;
}
