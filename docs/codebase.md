# Codebase

`trestle codebase` shows the structure of a commit: its modules and their packages, the imports between them, the imports that cross a boundary their language defines, the generated, vendored and ignored parts of the tree, and who owns what. It computes everything from the [repository index](repository-index.md) and a few files of the commit: `CODEOWNERS`, `.trestle/ignore` and each `module-info.java`. It reads them from the Git object store, never from the working tree, and runs nothing.

## The command

```text
trestle codebase [--commit REF] [--format text|json] [--directory PATH]
```

- `--commit REF`: the commit to describe, `HEAD` by default. When the index has no snapshot of it, the command builds one first, as `trestle index build` does.
- `--format text|json`: text by default. Text wraps at 60 columns and has color only on a terminal.
- `--directory PATH`: the setup folder whose index to use, as for `trestle index`.

Exit codes are those of `trestle index` (see [exit codes](exit-codes.md)).

## What it shows

Modules. A directory holding a dependency manifest is a module root. The manifests are those of the launch languages: `go.mod`, `package.json`, `pyproject.toml`, `requirements*.txt`, `Pipfile`, `Cargo.toml`, `Gemfile`, `*.gemspec`, `pom.xml`, `build.gradle`, `build.gradle.kts`, `composer.json`, `CMakeLists.txt`, `vcpkg.json`, `conanfile.txt`, `*.csproj`, `packages.config`, `Directory.Packages.props` and `Package.swift`. A file belongs to the module of the nearest root above it. Files under no root group by their top-level directory, and files at the root under no root manifest form the module `.`. A manifest that is vendored, generated or ignored, or that lies under a `testdata`, `fixtures` or `__fixtures__` directory, is not a root.

For each module the map gives its manifests, its languages (most used first), its file count, its level, its owners, its imports from outside the repository, its packages and the imports between them. Vendored and ignored files belong to no module.

Packages. A package is a directory of a module that holds code files (source, test or generated files of an analysed language). A module with one manifest at the top of a large tree still shows its inner structure through its packages.

Imports. Edges come from the imports the index resolves (see [repository index](repository-index.md#reference-candidates)). An edge between modules, or between packages of one module, counts the imports that reach it and names the first one found. An import counts once for each module or package it reaches. Only source and generated files count: a test may import a package that imports its own, which is no cycle in the program. An import that resolves to no file of the repository, such as one of an external package, is counted on its module as an import from outside the repository. Imports of vendored or ignored files are left out.

Levels and cycles. A module that imports no other module of the repository has level 0; any other module has one more than the highest level of a module it imports. Modules that import each other, directly or through each other, form a cycle and share one level. Packages get levels and cycles the same way within their module.

Boundary breaches. An import breaches a boundary when its language forbids it, whatever the build does. Each breach names its rule, the import's file and line, the importing and imported modules, the imported package, and a reason. There are two rules:

- `go_internal`: a Go package whose import path has an element `internal` may be imported only from the tree rooted at the parent of the last such element. Import paths come from the `go.mod` files the index read, so this holds across the modules of a repository. A directory under no `go.mod` stands for its own import path. Every import of a Go file counts, tests included.
- `java_module_exports`: when a module has a `module-info.java` among its source files (the one nearest its root if there are several), the directory of that file is its source root, and another module may import only the packages it exports: with `exports pkg;`, or with `exports pkg to name;` naming the importing module's own declared name. A module without a `module-info.java` has no such rule, and imports from Java tests are left out. Only `module` and `exports` are read; comments are skipped and nothing is evaluated.

C# `internal`, Rust `pub(crate)` and Swift `internal` are not checked: the index records whether a definition is public but does not resolve a reference in another module to its definition.

Areas. Each generated, vendored or ignored file belongs to one area: the highest directory all of whose files are of that kind, written with a trailing `/`, or the file itself when its directory holds other files too. Generated and vendored come from the roles of the index.

Owners. The map reads the first `CODEOWNERS` file of `.github/CODEOWNERS`, `CODEOWNERS` and `docs/CODEOWNERS`, in that order. The last rule that matches a file gives its owners, and a rule without owners leaves its files without one. A pattern matches a file or a directory above it, except that a pattern ending in `/*` matches only the files directly in its directory. A module's owners are the owners of any of its files. Patterns and owner names are shown as written. Text output quotes any that hold characters a terminal could act on.

## The ignore file

`.trestle/ignore` at the root of the commit removes paths from the map. Ignored files belong to no module, take part in no import, and appear only as ignored areas. Only the file in the commit being described is read, never one in the working tree. It does not change what a review reviews.

It uses gitignore syntax. This subset is supported, and `CODEOWNERS` patterns use the same subset without `!`:

- blank lines and lines starting with `#` are skipped; `\#` and `\!` start a pattern with that character;
- trailing spaces are dropped unless the last one follows a backslash;
- `!` puts back a path an earlier pattern removed, but not a path under a removed directory;
- a trailing `/` matches directories only;
- a `/` at the start or in the middle ties the pattern to the root; without one it matches a name at any depth;
- `*` and `?` match within one path segment, `[a-z]` and `[!a-z]` match one character of a class, and `\` escapes the next character;
- `**` as a whole segment matches any number of segments, and at the end one or more.

A line with more than 64 segments, more than two `**` segments or a malformed class is skipped, and the map says so.

## JSON

`--format json` prints one document:

| Field | Meaning |
| --- | --- |
| `contract` | `open-trestle/codebase`. |
| `schema_version` | `1`. |
| `commit` | The commit described. |
| `complete` | `false` when the index or a limit left something out. |
| `incomplete` | The reasons, from the list under [Limits](#limits). |
| `modules` | Each with `root`, `manifests`, `languages`, `files`, `level`, `owners`, `unresolved_imports`, `packages` (each with `path`, `languages`, `files` and `level`), `edges` and `cycles` between its packages. |
| `edges` | The imports between modules: `from`, `to`, `imports`, and `example` with `path` and `line`. |
| `cycles` | Lists of modules that import each other, each in path order. |
| `areas` | Each with `kind` (`generated`, `vendored` or `ignored`), `path` and `files`. |
| `owners` | `file`, the CODEOWNERS file read, and `rules`, each with `line`, `pattern` and `owners`. |
| `rules` | The boundary rules checked: `go_internal` when the commit has Go files, `java_module_exports` when a `module-info.java` was read. |
| `breaches` | Each with `rule` (`go_internal` or `java_module_exports`), `at` with `path` and `line`, `from` and `to` (modules), `package` and `reason`. |

Every path, pattern, owner name and module or package name comes from the repository and is untrusted text. A reason quotes each name up to 200 bytes.

## Changes of direction

`trestle index query boundaries --base REF` prints, as JSON, the breaches of `--commit` and each edge between modules that `--commit` has and `--base` lacks when it either reverses an edge of the base (`reversed`) or puts its modules in a cycle they did not share in the base (`closes_cycle`, with the cycle). Each change carries the edge with its first import. `complete` and `incomplete` cover both maps.

## In reviews

A [review](local-model-review.md#review-context) with a usable repository index sends both models the facts of the map as the `codebase` object, the first field of the finder's and the checker's request. The checker gets the same object as the finder.

- `overview` describes the base commit: `modules`, each with an `id` (`m1`, `m2` and so on), `root`, `level`, `languages`, `files` and `owners`; `edges` between modules with their `imports`; `rules`, the boundary rules checked; and `owners`, each CODEOWNERS owner with an `id` (`o1` and so on) and its `name`. `complete` and `incomplete` are those of the base map. While the overview is not cut it depends only on the base commit, so reviews on the same base send the same opening bytes. A cut overview keeps the modules nearest the change, so it can differ between changes; the members of one review set still send the same bytes, as they share the facts and the budget.
- `change` gives `files`, each changed file with its `module` and its `owners` under the base CODEOWNERS rules; `new_modules`, modules of the head the base lacks, with `id` and `root`; and `boundaries`, the imports on changed lines that cross a module boundary. Each boundary has `path`, `line`, `import` as written, `from` and `to` module IDs, and a `kind`: `violates_rule` with the `rule` it breaks, `reverses_direction` when the base has the opposite import, `creates_cycle` when the two modules end up in a cycle, or `new_module_edge` for any other import between modules the base did not have. Boundaries are listed in that order of kinds, rule violations first. `complete` is `false` when the head map is incomplete or a changed file's diff was approximate, such as a diff past its budget; the imports on its lines are not examined, and `files_not_examined` counts those files. A changed file that the [review config](config.md#excluded-files) leaves out is not in `files`, and the imports it adds are not in `boundaries`.

The object takes what the changed sources and the stated intent leave of the request's budget, at most a tenth of the budget and 24 KiB, so changed code keeps priority: when a request is over its ceiling, the object is cut or left out before any changed hunk. Each repository text in it is a field the secret scan reads, and the scan reads at most 256 fields in one request, so the object also takes only the fields the rest of the request leaves, with room kept for the candidates of the checker's request. The change lists at most 8 files and 6 boundaries and counts the rest in `files_not_listed` and `boundaries_not_listed`; the index passes at most 64 boundaries to the review, the first by kind. The overview lists at most 32 module roots and owner names together. Over a bound it drops modules by their distance over import edges from the modules the change names, the farthest first, counts them in `modules_omitted`, and keeps only the owners still named. When even the change's own modules do not fit, the change lists fewer files, then fewer boundaries. An entry whose repository text cleaning would change, such as a root with a control character, is skipped and counted, and so are the edges and boundaries of a skipped module. The context manifest records the counts and, in `omitted_for`, the causes of what was left out: `byte_budget`, `field_bound`, `evidence_cap` or `inconsistent_facts`. When the object is left out it records the reason: `codebase_unavailable` when the review had no facts (no index, a commit the index did not reach, a file of the map that could not be read, or maps that took longer than their share of the time), `codebase_inconsistent` for facts whose commit, indexes or counts are not valid, and `codebase_budget` or `codebase_fields` when no file or boundary of the change fits the bytes or the fields left. The review runs either way. The walkthrough's `codebase facts:` line says what was sent.

IDs, levels, counts, rules and kinds are host facts. Roots, paths, owner names and imports are repository text: each is a separate field of the [secret scan](privacy.md) (`codebase_text`), an entry whose text has control characters is skipped, and the [contract](prompt-injection-boundary.md#codebase-facts) tells both models they are data. A boundary is a fact, not a finding; a finding about one is located on the import's line in the changed hunk.

## Limits

| Limit | Default | Reason when reached |
| --- | --- | --- |
| Modules | 1,000 | `module_limit` |
| Packages, all modules together | 20,000 | `package_limit` |
| Edges, of modules and packages together | 50,000 | `edge_limit` |
| Cycles reported | 100 | `cycle_limit` |
| Areas | 500 | `area_limit` |
| CODEOWNERS rules | 2,000 | `owner_rule_limit` |
| Ignore file rules | 1,000 | `ignore_rule_limit` |
| Checks of a path against a rule | 20,000,000 | `pattern_work_limit` |
| Size of `CODEOWNERS` and of `.trestle/ignore` | 256 KiB | `owners_file_not_read`, `ignore_file_not_read` |
| Breaches | 1,000 | `breach_limit` |
| `module-info.java` files read, and the size of each | 1,000 and 256 KiB | `module_info_not_read` |

A file that could not be read gives the same reason as one that is too large. A `module-info.java` that declares no module, has no closing brace or holds a name longer than 1,024 bytes is not used and gives `module_info_not_read`. A skipped line gives `owners_pattern_skipped` or `ignore_pattern_skipped`, and an incomplete index gives `index_incomplete`. The search for cycles visits each module, package and edge once, so the limits on those bound it too.
