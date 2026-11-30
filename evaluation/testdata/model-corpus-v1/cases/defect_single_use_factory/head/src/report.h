#pragma once

#include <ostream>
#include <string>
#include <utility>
#include <vector>

struct Row {
    std::string name;
    long cents;
};

class Report {
public:
    explicit Report(std::vector<Row> rows) : rows_(std::move(rows)) {}

    long total() const;
    void writeCsv(std::ostream& out) const;

private:
    std::vector<Row> rows_;
};
