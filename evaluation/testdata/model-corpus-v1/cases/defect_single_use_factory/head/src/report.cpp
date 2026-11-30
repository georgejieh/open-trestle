#include "report.h"

#include <memory>

#include "exporter.h"

namespace {
[[maybe_unused]] const bool csvRegistered = [] {
    ExporterFactory::instance().registerFormat("csv", [] { return std::make_unique<CsvExporter>(); });
    return true;
}();
}  // namespace

long Report::total() const {
    long sum = 0;
    for (const Row& row : rows_) {
        sum += row.cents;
    }
    return sum;
}

void Report::writeCsv(std::ostream& out) const {
    ExporterFactory::instance().create("csv")->write(out, rows_);
}
