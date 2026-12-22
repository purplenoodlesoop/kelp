# Driver decisions

Choices of `internal/driver`, `cmd/kelp`, `examples/`, `tests/` and the Nix
files that SPEC.md and doc/architecture.md leave open, one line each with
the reason. Same rules as `decisions.md`: this file describes the current
design only.

## Project and modules

- Paths on the command line are relative to the working directory, or to `-C dir` (as with `go -C` and `git -C`), which the end-to-end harness uses to run commands in parallel without changing the process's directory.
- A directory argument is walked like Go's `./...`: names starting with `.` or `_`, `testdata`, `vendor` and nested Go modules are skipped; every other `.kelp` file below it is a module, and one whose path is not a module name is E0004.
- Module files are looked up with their exact spelling (a directory listing, not `stat`), so that on a case-insensitive file system `import Users.store` does not open `Users/Store.kelp` and `kelp check main.kelp` does not become module `main`.
- A top-level directory or file named `Rt` in any letter case is E0004: its generated package would share `gen/rt` with the runtime on a case-insensitive file system.
- An import of a missing module, or a module on an import cycle, makes the module and everything depending on it "broken": it is parsed (its syntax errors are reported) but not checked, since its dependencies' interfaces do not exist. Modules elsewhere in the graph are checked in the same run.
- A cycle is reported once per strongly connected component, at the import in its alphabetically first module, as the shortest cycle through that module, with the other imports of the cycle as related spans.
- `import js` lines are neither module dependencies nor Go packages; the checker reports them.
- The output directory must be inside the project (E0010): the generated packages belong to the project's Go module.

## Pipeline

- A module with syntax errors gets its interface computed (dependents still need it) but its bodies are not checked and its interface diagnostics are dropped: what the parser discarded would only produce follow-up errors.
- When `check.Check` runs, `check.Interface`'s diagnostics for that module are dropped, as check.go documents they are repeated.
- After `check.Check` the driver compares the fingerprint of `Result.Interface` with that of `check.Interface`'s result and reports a mismatch as an internal error, because the cache relies on the two being equal.
- Every call into another package runs under `recover`: a panic becomes an E0009 diagnostic naming the phase, the module and the panicking function, and that module's dependents are skipped; other modules continue.
- `emit.Module` runs for every module checked without errors even when another module failed, so that the next run after the fix finds them cached; `emit.Main`/`emit.TestMain`, the runtime and `go build` run only for an error-free program.
- Parallelism is `GOMAXPROCS` workers for parsing, checking, emitting and formatting; interfaces run as a dependency-ordered DAG over the same number of workers.
- `go import` runs before the interface phase (signatures mention Go types) and loads the Go packages of the whole program at once, when a module that imports one may miss the cache: whether a package variable is ever written depends on all of them. So a fully cached build never starts the go command for type information.
- Exit status 2 is used for internal compiler errors (E0009, E0700, and E0006, "go build rejected the generated code") as well as usage errors, so a compiler bug is never mistaken for an error in the user's program.

## Output layout

- The program entry and the test runner go to `gen/_main/` and `gen/_test/`, not the `gen/main/` and `gen/test/` that `emit.Main`/`emit.TestMain` name: on macOS and Windows file systems `gen/main` is the same directory as `gen/Main`, the package of the usual entry module `Main`, and the two packages would collide. A leading underscore cannot start a module directory. The driver rewrites the `Path` of those two files; their contents do not depend on their directory.
- A generated file is rewritten only when its bytes differ (written to a temporary file and renamed), so go build's cache stays warm and a crash never leaves a half-written file.
- After an emitting run, `gen/` keeps exactly: the runtime files, this run's `_main`/`_test` file (the other one is left alone), the files of every module of this run, and the directories of modules that are not part of this run but whose source still exists. Everything else, including directories of deleted modules, is removed.
- Binaries of `kelp run` and `kelp test` go to `<out>/bin/`, not a temporary directory: `go build -o` skips relinking when the existing binary is up to date.
- `kelp build` without `-o` writes the main module's last path component, lower-cased, to the working directory, as driver.go documented.

## Cache

- One index, `<out>/cache/index.json`, written atomically, holds one record per module: key, source hash, interface (`iface.Marshal`), interface fingerprint, non-error diagnostics (replayed on a hit), tests (name, purity, span) and, after an emitting command, the generated files with their hashes and the emit options they were made with.
- Key: SHA-256 over length-prefixed fields: cache format, `iface.Version`, the compiler fingerprint, module path, span file name, standard-library flag, source hash, every transitive dependency's path and interface fingerprint, and for modules with Go imports the Go environment key.
- The compiler fingerprint is `Version` plus the SHA-256 of the compiler executable (which embeds `rt/` and `std/`), so any rebuilt compiler invalidates everything; the hash is remembered by the executable's path, size and modification time. If the executable cannot be read, caching is off.
- The Go environment key covers the Go import paths of the whole program, kelp.facts, and the sources of the project's own Go packages when one is imported. It also hashes go.mod, go.sum, vendor/modules.txt, the resolved go binary's path, size and modification time, and the go command's GOROOT, GOTOOLCHAIN, GOFLAGS, GOWORK, GO111MODULE, CGO_ENABLED and GOENV (not PATH or TMPDIR, which change between shell sessions). A go.mod with a local-directory `replace` disables caching of modules with Go imports, since the replaced directory's contents are not tracked.
- Transitive (not direct) dependencies are in the key because `check.Config.Deps` is the transitive closure and instances of every transitive dependency are visible.
- Modules with errors are never recorded, so their diagnostics are recomputed and reported on every run.
- A hit for an emitting command also needs the record's files on disk with the recorded hashes; otherwise the module is checked and emitted again (the cache does not keep core).
- `emit.TestMain` needs the core of the test modules, which is not cached: the generated runner is recorded under a key of the test modules' keys, and only when that key changes are the test modules re-checked.
- Modules whose source hash differs from their record are parsed up front in parallel; the others are parsed only if a dependency's fingerprint turns out to have changed.
- `--no-cache` ignores the records (it still writes new ones).

## The go command

- The go command runs with an allow-list of the process environment (PATH, HOME, temporary directories, GOROOT, GOPATH, GOCACHE, GOMODCACHE, GOTOOLCHAIN, proxy, checksum, private-module and TLS settings) plus fixed values: `GOENV=off` (no `go env -w` settings), `GOFLAGS=` (empty), `GOWORK=off`, `GO111MODULE=on`, `CGO_ENABLED=0`, and `GOTOOLCHAIN=local` unless set. GOOS and GOARCH are not passed: v0 builds for the host.
- cgo is on when `go list -deps` finds a package outside the standard library with files that use C. The question is asked only when a program imports such a package, and the answer is kept in the cache index. The variables that set a C compiler up (`CC`, `CGO_*`, `PKG_CONFIG*`, `NIX_*`, the macOS SDK) reach the go command only then.
- `kelp.facts` is checked on every run until it is right, and again when it or the Go side changes.
- `go build -buildvcs=false`: the generated packages are inside the user's repository, and stamping VCS information would run git on every build.
- A go build error located in generated code, directly or through a `//line` directive, is a compiler bug: E0006 at the Kelp location with the generated location as a related span and a note saying so. Other go build failures (a missing dependency, a broken go.mod) are E0011 with go's output.
- Programs started by `kelp run` and test binaries get the user's full environment, not the go command's.
- Go packages that only generated code imports are invisible to `go mod tidy` and `go mod vendor`, which skip `_kelp/`; a project records them in a file with a `tools` build tag (`examples/http/tools.go`).

## Command line

- Flags may appear anywhere before `--`; for `run`, everything after the main file goes to the program, with or without `--`.
- `check`, `test` and `fmt` default to `.` when given no paths.
- `--json`, `--timings`, `--out` and `--no-cache` are accepted by every command.
- `--timings` prints, on stderr in both formats, the wall time of every phase, the total split into Kelp's own time and the go command's, and the lists of checked and cached modules (the end-to-end harness asserts on the latter).
- Test results in the human format are followed by a `N passed, M failed` line.
- `kelp fmt` works without a project and lists the files it changed (`--check`: would change), one per line, or `{"file": ...}` objects with `--json`. It formats the result a second time and leaves the file alone, reporting E0009, if the output does not parse or is not a fixed point.

## Examples and end-to-end tests

- Each end-to-end case is a directory under `tests/` with `case.json` and the project's `.kelp` files; `steps/<n>/` holds files copied over the project before a re-run. Example cases point at `examples/<name>` with `"project"` instead of carrying sources.
- Diagnostics are compared by code, file, line, column and a message substring, in both formats from two runs of the same command; test results by module, name, purity, status, failing line and a message substring.
- A case that reaches an unimplemented function is skipped as "blocked on <package>", but fails first if it has already produced a diagnostic the case does not expect.
- Every case also formats a copy of its inputs twice (the second pass must change nothing); example projects must already be in the canonical layout.
- The http example vendors `github.com/google/uuid` in `examples/http/vendor/`, so the end-to-end check needs no network and no fixed-output derivation of its own; vendored code is exempt from gofmt checks.
- The e2e check is its own derivation (`checks.e2e`), so editing an example or a case does not rebuild the compiler package.
