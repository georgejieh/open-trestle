#include <getopt.h>
#include <stdio.h>

static int verbose;

int main(int argc, char **argv)
{
    int opt;
    while ((opt = getopt(argc, argv, "v")) != -1) {
        if (opt == 'v') {
            verbose = 1;
        }
    }
    printf("%d\n", verbose);
    return 0;
}
