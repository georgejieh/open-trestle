#include "text.h"

const char *clean(const char *value) {
    while (*value == ' ') {
        value++;
    }
    return value;
}
