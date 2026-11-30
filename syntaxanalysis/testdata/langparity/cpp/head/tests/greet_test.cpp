#include <gtest/gtest.h>

#include <string>

std::string greet(const std::string &name, bool excited);

TEST(Greet, UsesName) {
    EXPECT_EQ(greet("Ada", false), "Hello, Ada");
}
