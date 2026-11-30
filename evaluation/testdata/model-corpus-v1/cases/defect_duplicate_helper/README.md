# defect_duplicate_helper

Kind: defect. Language: Rust. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head adds a `year` field, `Article::url_path` and a private function to `src/article.rs`. `src/text.rs` and `src/lib.rs` are unchanged.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
