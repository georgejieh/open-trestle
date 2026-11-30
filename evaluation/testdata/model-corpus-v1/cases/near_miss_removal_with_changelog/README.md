# near_miss_removal_with_changelog

Kind: near miss. Language: PHP. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head deletes `format_cents()` from `src/money.php` and adds a line to `CHANGELOG.md`. `templates/invoice.php` is unchanged.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
