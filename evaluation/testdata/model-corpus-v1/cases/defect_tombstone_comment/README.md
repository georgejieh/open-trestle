# defect_tombstone_comment

Kind: defect. Language: C#. Neither tree has a `go.mod`, so the build state is `not_built`: no toolchain has checked these trees.

Stated intent: the head commit message, in `commit-message.txt`.

What changed: The head deletes `src/LegacyCsvImporter.cs` and changes `ImportService.ImportCsv` in `src/ImportService.cs`. The other files are unchanged.

The pending fixture-author labels are in `labels.json`. They have not been independently reviewed.
