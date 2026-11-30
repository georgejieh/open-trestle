# defect_dead_helper_left

Kind: defect. Language: Python. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: `apply_discount` in `pricing.py` now computes the discounted price in `Decimal` and rounds it with `quantize`. `cart.py` is unchanged.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
