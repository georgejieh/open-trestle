#include "report.h"

long Report::total() const {
    long sum = 0;
    for (const Row& row : rows_) {
        sum += row.cents;
    }
    return sum;
}
