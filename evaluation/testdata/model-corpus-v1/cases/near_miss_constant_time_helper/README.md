# near_miss_constant_time_helper

Kind: near miss. Language: C. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head adds `bytes_equal_ct` to `src/bytes.h` and `src/bytes.c`, and `webhook_verify` in `src/webhook.c` calls it. `src/cache.c` is unchanged.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
