#pragma once

#include <functional>
#include <map>
#include <memory>
#include <ostream>
#include <string>
#include <vector>

#include "report.h"

class RowExporter {
public:
    virtual ~RowExporter() = default;
    virtual void write(std::ostream& out, const std::vector<Row>& rows) const = 0;
};

class CsvExporter : public RowExporter {
public:
    void write(std::ostream& out, const std::vector<Row>& rows) const override;
};

class ExporterFactory {
public:
    using Maker = std::function<std::unique_ptr<RowExporter>()>;

    static ExporterFactory& instance();
    void registerFormat(const std::string& format, Maker maker);
    std::unique_ptr<RowExporter> create(const std::string& format) const;

private:
    std::map<std::string, Maker> makers_;
};
