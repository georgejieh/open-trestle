cmake_minimum_required(VERSION 3.16)
project(greet C)

find_package(unity REQUIRED)

add_library(greet src/greet.c src/text.c)
add_executable(test_greet tests/test_greet.c)
target_link_libraries(test_greet greet unity::framework)

enable_testing()
add_test(NAME test_greet COMMAND test_greet)
