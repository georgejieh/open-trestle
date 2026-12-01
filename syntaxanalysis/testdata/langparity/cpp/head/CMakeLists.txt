cmake_minimum_required(VERSION 3.16)
project(greet CXX)

find_package(GTest REQUIRED)

add_library(greet src/greet.cpp src/text.cpp)
add_executable(greet_test tests/greet_test.cpp)
target_link_libraries(greet_test greet GTest::gtest_main)

enable_testing()
include(GoogleTest)
gtest_discover_tests(greet_test)
