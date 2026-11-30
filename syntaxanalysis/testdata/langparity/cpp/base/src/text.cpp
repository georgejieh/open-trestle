#include "text.hpp"

std::string clean(const std::string &value) {
    const auto start = value.find_first_not_of(' ');
    if (start == std::string::npos) {
        return "guest";
    }
    return value.substr(start);
}
