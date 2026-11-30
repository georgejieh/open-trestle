# defect_undeclared_default_change

Kind: defect. Go semantics: go 1.22, declared in both trees' `go.mod`. Both trees build with the standard library only.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head adds `normalize` to `accounts.go` and uses it in `Register` and `Lookup`, and changes `SessionLifetime` in `session.go`.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
