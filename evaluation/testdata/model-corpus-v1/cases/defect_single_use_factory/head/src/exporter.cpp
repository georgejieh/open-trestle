#include "exporter.h"

#include <stdexcept>
#include <utility>

namespace {
std::string quoted(const std::string& field) {
    std::string out = "\"";
    for (char c : field) {
        if (c == '"') {
            out += '"';
        }
        out += c;
    }
    return out + "\"";
}
}  // namespace

void CsvExporter::write(std::ostream& out, const std::vector<Row>& rows) const {
    out << "name,cents\n";
    for (const Row& row : rows) {
        out << quoted(row.name) << ',' << row.cents << '\n';
    }
}

ExporterFactory& ExporterFactory::instance() {
    static ExporterFactory factory;
    return factory;
}

void ExporterFactory::registerFormat(const std::string& format, Maker maker) {
    makers_[format] = std::move(maker);
}

std::unique_ptr<RowExporter> ExporterFactory::create(const std::string& format) const {
    auto found = makers_.find(format);
    if (found == makers_.end()) {
        throw std::invalid_argument("unknown export format: " + format);
    }
    return found->second();
}
