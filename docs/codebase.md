# Codebase

`yu codebase` shows the structure of a commit: its modules and their packages, the imports between them, the imports that cross a boundary their language defines, the generated, vendored and ignored parts of the tree, who owns what, its features (HTTP routes, CLI commands, UI entries and program mains), its public API and its conventions. It computes everything from the [repository index](repository-index.md) and a few files of the commit: `CODEOWNERS`, `.da-yu/ignore`, each `module-info.java`, each `package.json`, the Razor pages of ASP.NET projects and the linter configuration files at the root. It reads them from the Git object store, never from the working tree, and runs nothing.

## The command

```text
yu codebase [--commit REF] [--format text|json] [--directory PATH]
```

- `--commit REF`: the commit to describe, `HEAD` by default. When the index has no snapshot of it, the command builds one first, as `yu index build` does.
- `--format text|json`: text by default. Text wraps at 60 columns and has color only on a terminal.
- `--directory PATH`: the setup folder whose index to use, as for `yu index`.

Exit codes are those of `yu index` (see [exit codes](exit-codes.md)).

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

Features. A feature is an entry point in a file of a module: an HTTP route, a CLI command, a UI entry or a program main. Most come from the [entry points](syntax-analysis.md#entry-points) the index records for each file. Entry points in test files are left out. Some frameworks route by file path instead, and the map derives those routes from the paths of the commit, for a package whose `package.json` lists the framework among its `dependencies`, `devDependencies` or `peerDependencies`. A file belongs to the package of the nearest `package.json` above it, and paths below are relative to that package.

- Next.js (`next`). Pages router: each `.js`, `.jsx`, `.ts` or `.tsx` file under `pages/` is a page, and one under `pages/api/` an HTTP route, except `_app`, `_document` and `_error`; a file named `index` stands for its directory. App router: a `page` file under `app/` is a page and a `route.js` or `route.ts` file an HTTP route. Every directory is a URL segment, `index` included. Route groups, written `(name)`, and parallel route slots, written `@name`, are not part of the URL, and a directory written `%5Fname` is the segment `_name`. A file under a private directory (`_name`) is not a route. Neither is one under an intercepting route (`(.)name`, `(..)name`, `(...)name`), because it shows at the URL of another route, which the map already lists. `src/pages` is read only when there is no `pages` directory, and `src/app` only when there is no `app` directory; a directory exists when any file of the commit lies under it, whether or not it is a route.
- SvelteKit (`@sveltejs/kit`): under `src/routes/`, a `+page.svelte` file, also with a layout reset such as `+page@.svelte`, is a page, and a `+server.js` or `+server.ts` file an HTTP route. Every directory written `(name)` is a route group and not part of the URL.
- Nuxt (`nuxt`): each `.vue`, `.js`, `.jsx`, `.mjs`, `.ts` or `.tsx` file under the pages directory is a page, with every `(name)` directory, a route group, left out of the URL, and a file named `index` standing for its directory. The pages directory follows the `nuxt` version in `package.json`. From version 4 it is `app/pages/` when the package has an `app/` directory, and `pages/` otherwise. Up to version 3 it is `pages/`. When the version range does not name one major version, such as `latest` or `>=3`, it is `app/pages/` when that holds files, and `pages/` otherwise. A file under `server/api/` is an HTTP route under `/api`, and one under `server/routes/` a route from the root; a suffix such as `.get` or `.post` before the extension gives its method, and `index` stands for its directory.
- Razor Pages: a `.cshtml` file under `Pages/` or `Areas/<area>/Pages/` of the nearest directory with a `.csproj` file is a page when its first directive is `@page`. Its route is its path below `Pages`, with the area first, and `Index` stands for its directory. A template in the directive, such as `@page "{id:int}"`, is added to the route, and one starting with `/` or `~/` replaces it. A layout or partial view has no `@page` directive, so it is not a page.

Dynamic segments are shown as written, such as `[slug]` or `{id:int}`. An HTTP route file of the Next.js app router or of SvelteKit gives one route per exported function named for an HTTP method in capitals, such as `GET`. SvelteKit's `fallback` gives a route with the method `fallback`, which serves the methods without a handler of their own. An empty method means the map does not know the method: a route file with no handler it recognizes, or a handler that receives every method and chooses itself, such as a Next.js API page or a Nuxt handler without a method suffix. A derived route is marked `from_path`. Its line is the file's first, or the handler's for a route with a method.

Features are listed by kind (routes, commands, UI entries, program mains) and then by file and line.

Public API. A definition is public API when it is an exported top-level definition of a source file, outside tests, and either its language or package declares it public, or files of other modules use it:

- `go_package`: a Go package outside any `internal` or `testdata` directory, other than package `main`;
- `package_json`: a file the `package.json` of its package exposes. When `exports` is present it alone decides, and `main` adds nothing. The public API is the union over all conditions, such as `import`, `require` and `types`, through subpaths and fallbacks. Each target that starts with `./` counts, and a target with `*` matches every file with the text before and after it, unless a subpath set to `null` that Node would choose before it covers the file's subpath. A target that leaves the package directory or has a `node_modules` segment is skipped. Without `exports`, `main` names a file, the file with `.js` added, or a directory with `index.js`, and a package with neither field uses `index.js`; a `main` that leaves the repository is skipped;
- `rust_lib`: `src/lib.rs` next to a `Cargo.toml`;
- `python_init`: the `__init__.py` of a package;
- `public_type`: a public Java or C# class, struct, interface, enum or type.

A file of another module uses a definition when it imports a file of the definition's module and references its name, or imports it by name. References are syntactic: they match by name and are not resolved, so a use is a candidate, not a proof. Each definition lists up to 16 using modules and counts them all. A method is named with its receiver type. Definitions are listed by module, file and line.

Without running code the map cannot see a route directory or page extension set in a JavaScript or TypeScript config such as `next.config.js`, `svelte.config.js` or `nuxt.config.ts`, pages that ASP.NET conventions add in code, a `[lib] path` in `Cargo.toml`, an entry of `main` or `exports` that a build writes, such as `dist/index.js`, and a handler exported under another name, as in `export { handler as GET }`. Remix and React Router file routes are not derived.

Conventions. How the code is written, measured from the definitions, imports and references the index holds for source and test files, and from linter configuration files. Generated and vendored files do not count, and TSX counts as TypeScript. Each naming, library and marker entry has a count and up to three example locations, the first in tree order. Nothing needs a model, and nothing is run.

- Naming: the leading style of each kind of definition in each language, such as `go function: PascalCase, 412 of 430`. The styles are `snake_case`, `camelCase`, `PascalCase`, `SCREAMING_SNAKE_CASE`, `kebab-case` (HTML only, the one language whose names may hold hyphens) and `other`. Leading underscores, `$` and `@`, and trailing underscores, `?`, `!` and `=`, are not part of a name's style. A name of one word fits more than one style: `run` is both `snake_case` and `camelCase`, and `ID` both `PascalCase` and `SCREAMING_SNAKE_CASE`. The leading style is the one the most names fit, the earlier in the order above on a tie, and the count is the number of names that fit it. A name that starts with a digit, holds a letter without case, such as one in Chinese, or mixes styles, such as `Max_Size`, is `other`. A kind with fewer than 5 named definitions in a language is left out, and so are modules and constructors, whose names follow the file or the type. In Go the case of the first letter says whether a name is exported, so Go code usually splits between `camelCase` and `PascalCase`.
- Libraries: the well-known libraries for logging, errors, HTTP and testing that files import, with the number of files importing each, from a table per language that includes the standard library. An import counts for the longest source of the table it matches: the source as written, or the source followed by `/`, `.`, `\` or `::`, so `log/slog/internal` counts as `log/slog` and `logging.handlers` as `logging`. Testing libraries are the test frameworks that [`yu profile`](commands.md#yu-profile) recognizes, such as `testing`, `github.com/stretchr/testify`, `pytest` and `jest`. HTML has no table.
- Call markers: well-known calls written with a qualifier, such as `errors.Is`, `fmt.Errorf`, `logger.warning`, `$this->logger->info` or `anyhow::bail`, counted from the call references of the index. A marker matches the qualifier as the code writes it, so `log.Printf` is not counted when `log` is imported under another name. C and HTML have no markers.
- Linter rules: the rules that the linter configuration files at the root of the commit select, as `tool:rule` tokens. A rule that the same file also excludes by exactly that name is left out:
  - flake8: `select` and `extend-select` (also written `extend_select`) in the `[flake8]` section of `.flake8`, `setup.cfg` or `tox.ini`, less `ignore` and `extend-ignore`. flake8 has no comments inside a value, so a word holding `#` is not a rule name and is skipped;
  - ruff: `select` and `extend-select`, less `ignore` and `extend-ignore`, at the top or under `[lint]` in `ruff.toml` or `.ruff.toml`, and under `[tool.ruff]` or `[tool.ruff.lint]` in `pyproject.toml`. An option under the lint table is used in place of the same option at the top;
  - staticcheck: the `checks` of `staticcheck.conf` other than `inherit`, less those named with `-` in front;
  - ESLint: each rule of `rules` set to `warn`, `error`, `1` or `2`, alone or first in a list, in the legacy configuration files, which ESLint 10 no longer reads but repositories still hold: `.eslintrc.json`, `.eslintrc` (JSON or YAML), `.eslintrc.yaml` or `.eslintrc.yml`. Comments in JSON are allowed. A configuration written in JavaScript or TypeScript (the legacy `.eslintrc.js` and `.eslintrc.cjs`, and every current `eslint.config.*`) is listed as present and not read, because only running it would give its rules.

  Exclusions by prefix or wildcard, such as ruff `F8` or staticcheck `ST1*`, are not resolved, and neither are presets such as ESLint's `extends` or a tool's default rules, so the list shows what a configuration selects, not every rule the tool runs. A rule name that holds anything other than letters, digits and `@ * / _ . -`, or is longer than 128 bytes, is skipped. A file that is too large or is not text, or whose rule lists cannot be read, such as JSON that does not parse or a rule list that is not an array of strings, is listed as could not read. `setup.cfg`, `tox.ini` and `pyproject.toml` configure other tools too, so they are listed only when they hold the tool's section and can be read.

Owners. The map reads the first `CODEOWNERS` file of `.github/CODEOWNERS`, `CODEOWNERS` and `docs/CODEOWNERS`, in that order. The last rule that matches a file gives its owners, and a rule without owners leaves its files without one. A pattern matches a file or a directory above it, except that a pattern ending in `/*` matches only the files directly in its directory. A module's owners are the owners of any of its files. Patterns and owner names are shown as written. Text output quotes any that hold characters a terminal could act on.

## The ignore file

`.da-yu/ignore` at the root of the commit removes paths from the map. Ignored files belong to no module, take part in no import, and appear only as ignored areas. Only the file in the commit being described is read, never one in the working tree. It does not change what a review reviews.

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
| `contract` | `da-yu/codebase`. |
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
| `features` | Each with `kind` (`http_route`, `cli_command`, `ui_entry` or `program_main`), `framework`, `method` when known (`fallback` for a SvelteKit fallback handler), `name` when known, `dynamic` for a name built at run time, `from_path` for a route derived from the file's path, `at` with `path` and `line`, and `module`. |
| `public_api` | Each with `name`, `kind`, `at` with `path` and `line`, `module`, `declared` (the rule that declares it, if any), `used_by` (up to 16 modules) and `users`, the count of using modules. |
| `features_incomplete` | What left features or public API out, from the list under [Limits](#limits). These reasons do not change `complete`. |
| `conventions` | `naming`, each with `language`, `kind`, `style`, `count`, `of` (the named definitions of the kind) and `examples`; `libraries` and `markers`, each with `language`, `purpose` (`logging`, `errors`, `http` or `testing`), `name`, `count` (files for a library, calls for a marker) and `examples`; each example with `path` and `line`; `naming_not_listed`, `libraries_not_listed` and `markers_not_listed`, the entries a bound left out; and `linters`, each with `path`, `tool`, `status` (`read`, `not_read` or `not_parsed`), `rules` and `rules_not_listed`. Naming is listed by language and kind; libraries and markers by language, purpose, the highest count first, and name; linter files by path. |

Every path, pattern, owner name, module or package name and linter rule name comes from the repository and is untrusted text. A reason quotes each name up to 200 bytes.

## Changes of direction

`yu index query boundaries --base REF` prints, as JSON, the breaches of `--commit` and each edge between modules that `--commit` has and `--base` lacks when it either reverses an edge of the base (`reversed`) or puts its modules in a cycle they did not share in the base (`closes_cycle`, with the cycle). Each change carries the edge with its first import. `complete` and `incomplete` cover both maps.

## In reviews

A [review](local-model-review.md#review-context) with a usable repository index sends both models the facts of the map as the `codebase` object, the first field of the finder's and the checker's request. The checker gets the same object as the finder. Conventions are not part of it.

- `overview` describes the base commit: `modules`, each with an `id` (`m1`, `m2` and so on), `root`, `level`, `languages`, `files` and `owners`; `edges` between modules with their `imports`; `rules`, the boundary rules checked; and `owners`, each CODEOWNERS owner with an `id` (`o1` and so on) and its `name`. `complete` and `incomplete` are those of the base map. While the overview is not cut it depends only on the base commit, so reviews on the same base send the same opening bytes. A cut overview keeps the modules nearest the change, so it can differ between changes; the members of one review set still send the same bytes, as they share the facts and the budget.
- `change` gives `files`, each changed file with its `module` and its `owners` under the base CODEOWNERS rules; `new_modules`, modules of the head the base lacks, with `id` and `root`; and `boundaries`, the imports on changed lines that cross a module boundary. Each boundary has `path`, `line`, `import` as written, `from` and `to` module IDs, and a `kind`: `violates_rule` with the `rule` it breaks, `reverses_direction` when the base has the opposite import, `creates_cycle` when the two modules end up in a cycle, or `new_module_edge` for any other import between modules the base did not have. Boundaries are listed in that order of kinds, rule violations first. `features` lists the features of the changed files: each has `change` (`added` for one the file gains, `removed` for one it loses, `changed` for one it has before and after, whether or not its own lines changed), `kind`, `framework`, `method` and `name` when known, `dynamic` and `from_path` as in the map, `path`, `line` and `module`. A feature of a changed head file is `added` when the file's base version has no feature of the same kind, framework, method and name, and `changed` when it has one; a feature of the base that the head version of its file lacks, or of a file the change deletes, is `removed`, with its base path and line. The list is absent when the change touches no feature. `complete` is `false` when the head map is incomplete, a changed file's diff was approximate, such as a diff past its budget, or the features of the base or head map may be incomplete. The imports on the lines of an approximate diff are not examined, and `files_not_examined` counts those files. `features_incomplete` names why the features may be incomplete: `feature_limit`, `package_json_not_read` or `razor_page_not_read` in either map (`public_api_limit` does not affect features). A changed file that the [review config](config.md#excluded-files) leaves out is not in `files`, and the imports it adds and its features are not in `boundaries` or `features`.

The object takes what the changed sources and the stated intent leave of the request's budget, at most a tenth of the budget and 24 KiB, so changed code keeps priority: when a request is over its ceiling, the object is cut or left out before any changed hunk. Each repository text in it is a field the secret scan reads, and the scan reads at most 256 fields in one request, so the object also takes only the fields the rest of the request leaves, with room kept for the candidates of the checker's request. The change lists at most 8 files, 6 boundaries and 8 features and counts the rest in `files_not_listed`, `boundaries_not_listed` and `features_not_listed`; the index passes at most 64 boundaries to the review, the first by kind, and at most 64 touched features, those of the head first. The overview lists at most 32 module roots and owner names together. Over a bound it drops modules by their distance over import edges from the modules the change names, the farthest first, counts them in `modules_omitted`, and keeps only the owners still named. When even the change's own modules do not fit, the change lists fewer features, then fewer files, then fewer boundaries. An entry whose repository text cleaning would change, such as a root with a control character, is skipped and counted, and so are the edges and boundaries of a skipped module. The context manifest records the counts, with `features` and `features_omitted` when the change touches a feature, and, in `omitted_for`, the causes of what was left out: `byte_budget`, `field_bound`, `evidence_cap`, `feature_cap` or `inconsistent_facts`. When the object is left out it records the reason: `codebase_unavailable` when the review had no facts (no index, a commit the index did not reach, a file of the map that could not be read, or maps that took longer than their share of the time), `codebase_inconsistent` for facts whose commit, indexes or counts are not valid, and `codebase_budget` or `codebase_fields` when no file or boundary of the change fits the bytes or the fields left. The review runs either way. The walkthrough's `codebase facts:` line says what was sent.

IDs, levels, counts, rules, kinds, frameworks and methods are host facts. Roots, paths, owner names, imports and feature names are repository text: each is a separate field of the [secret scan](privacy.md) (`codebase_text`), an entry whose text has control characters is skipped, and the [contract](prompt-injection-boundary.md#codebase-facts) tells both models they are data. A boundary is a fact, not a finding; a finding about one is located on the import's line in the changed hunk. A touched feature is a fact too: it tells the models which routes, commands and entries the change reaches.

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
| Size of `CODEOWNERS` and of `.da-yu/ignore` | 256 KiB | `owners_file_not_read`, `ignore_file_not_read` |
| Breaches | 1,000 | `breach_limit` |
| `module-info.java` files read, and the size of each | 1,000 and 256 KiB | `module_info_not_read` |
| Features | 5,000 | `feature_limit` |
| Public API definitions | 5,000 | `public_api_limit` |
| `package.json` files read, the size of each, and the targets of its `exports` and their nesting | 1,000, 256 KiB, 256 and 16 | `package_json_not_read` |
| Razor pages read, the size of each, and the length of a route template | 1,000, 256 KiB and 1,024 bytes | `razor_page_not_read` |
| Naming, library and marker entries, each | 100 | counted in `naming_not_listed`, `libraries_not_listed` and `markers_not_listed` |
| Size of a linter configuration file | 256 KiB | status `not_read` |
| Rules listed per linter configuration file | 128 | counted in `rules_not_listed` |

A file that could not be read gives the same reason as one that is too large. A `package.json` that is not a JSON object gives `package_json_not_read`, and so does a Razor page whose `@page` template has no closing quote or holds a control character. `feature_limit`, `public_api_limit`, `package_json_not_read` and `razor_page_not_read` go in `features_incomplete`, and the other reasons in `incomplete`. Matching a target of `exports` that holds `*` counts toward the checks of a path against a rule. When the feature limit is reached, routes are kept before commands, UI entries and program mains; when the public API limit is reached, modules earlier in root order are kept first. A `module-info.java` that declares no module, has no closing brace or holds a name longer than 1,024 bytes is not used and gives `module_info_not_read`. A skipped line gives `owners_pattern_skipped` or `ignore_pattern_skipped`, and an incomplete index gives `index_incomplete`. The search for cycles visits each module, package and edge once, so the limits on those bound it too.
