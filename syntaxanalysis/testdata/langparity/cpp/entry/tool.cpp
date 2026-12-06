#include <getopt.h>

static int parse(int argc, char **argv) {
    return getopt_long_only(argc, argv, "h", nullptr, nullptr);
}

int main(int argc, char **argv) {
    return parse(argc, argv);
}
