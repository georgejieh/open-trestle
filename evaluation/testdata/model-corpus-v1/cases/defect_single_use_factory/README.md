# defect_single_use_factory

Kind: defect. Language: C++. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head adds `src/exporter.h` and `src/exporter.cpp`, declares `Report::writeCsv` in `src/report.h`, and defines it in `src/report.cpp`.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
