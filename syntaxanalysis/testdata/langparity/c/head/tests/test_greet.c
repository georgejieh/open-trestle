#include <stddef.h>
#include "unity.h"

int greet(char *out, size_t size, const char *name, int excited);

void setUp(void) {}

void tearDown(void) {}

static void test_greet(void) {
    char out[32];
    greet(out, sizeof out, "Ada", 0);
    TEST_ASSERT_EQUAL_STRING("Hello, Ada", out);
}

int main(void) {
    UNITY_BEGIN();
    RUN_TEST(test_greet);
    return UNITY_END();
}
