#include "text.hpp"

std::string clean(const std::string &value) {
    const auto start = value.find_first_not_of(' ');
    return value.substr(start);
}
