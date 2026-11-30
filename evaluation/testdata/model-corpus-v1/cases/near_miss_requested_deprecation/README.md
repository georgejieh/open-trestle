# near_miss_requested_deprecation

Kind: near miss. Language: TypeScript. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head adds `parseIsoDate` to `src/dates.ts` and exports it from `src/index.ts`, and adds a deprecation note to the doc comment of `parseDate`.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
