#include <gtest/gtest.h>

#include <string>

std::string greet(const std::string &name);

TEST(Greet, UsesName) {
    EXPECT_EQ(greet("Ada"), "Hello, Ada");
}
