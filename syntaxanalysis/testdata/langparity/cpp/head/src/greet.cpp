#include <cctype>
#include <string>

#include "text.hpp"

std::string greet(const std::string &name, bool excited) {
    return "Hello, " + clean(name) + (excited ? "!" : "");
}

std::string shout(const std::string &name) {
    std::string loud = clean(name);
    for (char &c : loud) {
        c = static_cast<char>(std::toupper(static_cast<unsigned char>(c)));
    }
    return loud;
}
