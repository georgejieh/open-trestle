# defect_intent_non_goal

Kind: defect. Language: HTML with inline JavaScript. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`. Project intent: `PRD.md`, the same in both trees, which the reviewer reads as a project intent document.

What changed: The head adds two `script` elements to `index.html`.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
