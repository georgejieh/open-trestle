#pragma once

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

private:
    std::vector<Row> rows_;
};
