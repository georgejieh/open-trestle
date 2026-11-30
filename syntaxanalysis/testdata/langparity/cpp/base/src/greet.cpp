#include <string>

#include "text.hpp"

std::string greet(const std::string &name) {
    return "Hello, " + clean(name);
}

std::string farewell(const std::string &name) {
    return "Goodbye, " + clean(name);
}
