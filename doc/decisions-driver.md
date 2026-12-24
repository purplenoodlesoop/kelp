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
- A build does not write to `gen/`. It keeps each generated file under the hash of its content and tells the go command, with an overlay, that `gen/` holds these (see "Many runs at once"). Only `kelp emit` writes there, for a reader and for Go tools. It rewrites a file only when its bytes differ.
- After `kelp emit`, `gen/` keeps exactly: the runtime files, the program's `_main` file, the files of every module of the program, and the directories of modules that are not part of it but whose source still exists. Everything else, including directories of deleted modules, is removed.
- `kelp build` without `-o` writes the main module's last path component, lower-cased, to the working directory, as driver.go documented.

## Many runs at once

- Any number of runs, of any commands and of different builds of the compiler, may use one project at a time (`internal/driver/shared.go` lists what lies in the output directory). No run waits for another's compiling, and each one sees the sources as it read them. So no run may change a file that another reads: a file is named after its content, is replaced as a whole, or belongs to one run.
- **An overlay in place of a shared `gen/`.** `go build -overlay` takes a list of files and where their content is. The packages keep their import paths `<out>/gen/...` in every run, so Go's build cache is shared and stays warm, also between two compilers, and positions do not change. It costs no time that can be measured: 180 ms with and without for an unchanged program of 490 files. A directory for each run would have other import paths, and Go would compile everything again. One lock around writing and `go build` would make runs wait for each other, most of their time. The overlay also hides what lies in `gen/` on disk.
- A generated file lies in `<out>/c<hash>/<Module/Path>/<hash>.go`, which is as deep as in `gen/`, because the relative `//line` directives start there. An error in generated code names this file.
- Each build of the compiler has a directory of its own, `c<hash>`, with its index, its files and what it knows about Go packages. Two compilers in turn once threw each other's cache away. The three used last are kept.
- The index is read at the start and written at the end. When another run wrote it in between, the run adds its own records to that one, under a lock held for as long as this takes. Which record of a module stays does not matter to correctness, as a record tells what it holds for.
- The runners of tests and benchmarks are kept by command and named modules, up to 64 of them, so `kelp test A` after `kelp test B` checks nothing again.
- A run links to a binary in its own directory, `<out>/runs/<name>/`, and starts that, so another run cannot put a different one in its place. It begins with a hard link to the last binary of the same command and modules (`<out>/bin/`), since `go build -o` does not link again what is up to date. The eight used last are kept. `kelp build -o` replaces the file named at once.
- **Deleting.** Every run holds a shared lock on `<out>/lock` until its program is built. A run that wrote something, or that sees the directory of another run, tries at that moment to get the lock for itself, without waiting. When it does, no other run is under way, and everything that the index does not name can go, with the directories of runs that were killed. When it does not, a later run does this. The kernel frees the lock of a killed process, so nothing has to guess by age. The directory of a run has its own lock, which is held while its program runs; that may be for days.
- `kelp emit` waits until no build is under way, because a build that has listed `gen/` must not find new files there. `<out>/gate`, which every run passes, keeps new ones from overtaking it. Runs of `kelp build --library` with the same directory take turns, by a lock on that directory.
- Where a file system has no locks, everything works but nothing is deleted.
- A run that is interrupted or asked to terminate asks the go command or the test binary to end and deletes its directory. A test binary also ends when kelp is killed: it holds a pipe that only kelp has the other end of (`rt/parent_unix.go`). The program of `kelp run` is the user's and is left alone, as `go run` does.
- `tests/many_runs_test.go` runs all commands of two compilers at once while the source is edited, and kills runs.

## Two Go packages for a module

- `kelp build`, `kelp run` and `kelp test` give the go command each module of the project as Nix's steps do: a package that importers compile against, and one with the bodies of the functions that are not generic, which package main alone imports. The go command compiles every importer of a package again when anything in it changed, and each importer's importers after that. With one package for a module, an edit of a body in a program of 230 modules waited for a chain of five packages (4.2 s) and then for the link (1.9 s); now it compiles one package and links.
- **What the interface package holds must not move with a body.** An instance that the compiler wrote for a body only, such as the comparison of an unnamed record, is not in it (`hidden`), nor are the temporaries of bodies (`needed`). Its local names are numbered anew for each declaration and its parameters have none (`steady`), since the names of parameters are part of what Go compares. The lines of generic functions and instances are in it, because a crash names them: an edit that moves one compiles the importers again, side by side.
- **Release builds, libraries and benchmarks are as before.** A release is one package, which Go inlines through. In a development build Go does not inline a function of another module any more unless it is generic: a loop of a billion calls of a one-line function took 2.2 s in place of 1.0. Nix's development builds were like that already.
- The first build compiles twice as many packages of the project, side by side: the same time on the clock and a fifth more of the processor. `Std` and `Lib` stay whole, since they change only with the compiler.
- Both parts lie beside the whole file, as deep in the directories, so `//line` directives need no change, and are deleted with it. Go refuses a function without a body in a package that is all Go; `-complete=false`, for the generated packages alone, says that this is meant.

## Cache

- One index for each build of the compiler, `index.json`, written atomically, holds one record per module: key, source hash, interface (`iface.Marshal`), interface fingerprint, non-error diagnostics (replayed on a hit), tests (name, purity, span) and, after an emitting command, the generated files with their hashes and the emit options they were made with.
- A record holds while its base is the same and what the check asked has the same answers. The base is a SHA-256 over cache format, `iface.Version`, the compiler fingerprint, module path, span file name, standard-library flag and source hash.
- **What was asked, and not what is imported.** The checker reads other modules only through `iface.Reader`, which notes every question (a name of a module, a type by its full name, an instance, the instances of Go types that lie with neither) with a hash of the answer; that there is no such thing is an answer too, since a new name can make another ambiguous. The checker is deterministic, so the same answers give the same result. No rule says what a module may depend on, so none can be forgotten. A module is thereby checked again exactly when something that it uses changed. Questions about a standard module are noted as one about all of it, because it changes only with the compiler.
- `below`, a hash over all interfaces under a module, made from those of its direct imports, tells in one comparison that no answer can have changed; the questions are gone through only when it differs. No list of everything under each module is made: with 2,000 modules those lists were most of the work.
- The key of a module, which others compare, is a hash of the base and all answers. A module has it after its check. What a module takes from Go is in it, and in the record in its own words:
- The checker asks Go through one interface, and each module has a recorder in front of it (`goimport.Asked`). The record holds every question with a digest of the whole answer, purity verdict included, and the Go environment key that last gave these answers. It holds while that key is the same, or when the same questions get the same answers again; a question that cannot be written down (a Kelp type inside a Go type) leaves only the first. So a new go.mod does not check every module again, and nothing has to be guessed from imports. It was guessed before, and wrongly: a module that calls a method on a Go value of another module imports no Go package, had nothing of Go in its key, and kept calling a method pure that no longer was.
- The compiler fingerprint is `Version` plus the SHA-256 of the compiler executable (which embeds `rt/` and `std/`), so any rebuilt compiler invalidates everything; the hash is remembered in `<out>/compilers.json` by the executable's path, size and modification time. If the executable cannot be read, caching is off.
- The Go environment key covers the Go import paths of the whole program, kelp.facts, and when one of the project's own Go packages is imported every `.go` and C file of the project and every file their `//go:embed` lines name. It also hashes go.mod, go.sum, vendor/modules.txt, GOROOT, CGO_ENABLED and the platform (not PATH or TMPDIR, which change between shell sessions). The VERSION file of the toolchain is in it too, since another one may be put in the same place. A go.mod with a local-directory `replace` has no such key, since the replaced directory's contents are not tracked: every run then asks again. `modfile.ParseLax` passes over `replace` lines, so whether there is one is read with `modfile.Parse`; a go.mod that this cannot read counts as having one. Go files under `vendor` are in the key by path, size and time, unless `vendor` is a link into the Nix store.
- A module above one with a wrong declaration is checked, for what is wrong in it as well, but not compiled to Go: the interface below has types that nobody knows.
- Modules with errors are never recorded, so their diagnostics are recomputed and reported on every run.
- A hit for an emitting command also needs the record's files on disk with the recorded hashes; otherwise the module is checked and emitted again (the cache does not keep core).
- Derived instances are written out from bodies in the class's module (`internal/derive`). A record lists the modules its files took bodies from, with their keys, and is not valid when one changed; what those modules asked about Go is in the record as well. The key of the whole module is used, not a hash of those bodies: they change with the functions they call. So any edit of a class's module checks the modules again that derive the class. When such a module comes from the cache, `check.Views` checks just the bodies that are needed.
- `emit.TestMain` needs the core of the test modules, which is not cached: the generated runner is recorded with a key made from the test modules' keys, and only when that key changes are the test modules re-checked.
- Modules whose source hash differs from their record are parsed up front in parallel; the others are parsed only if an answer turns out to have changed.
- A record is made from the interface in memory after all modules were checked, so nobody may change one: a message that listed similar names once sorted the field names of a type in place, and the cache then had the fields in the wrong order.
- `--no-cache` ignores the records (it still writes new ones).
- `recheck_test.go` holds this to two things. For an edit of each kind of declaration, the modules checked are those that use it. And after sequences of random edits, right and wrong, in Kelp and in Go, the diagnostics and the generated code are those of a build from nothing. `KELP_FUZZ_EDITS="40 300"` runs 40 sequences of 300.

## The go command

- The package of `kelp` brings the Go it was built with (nix/go.nix gives its place to the linker) and puts it before the PATH for what it starts itself, without GOROOT. With an older one found on the PATH, every import of a Go package was an error of its own as soon as `go.mod` asked for a newer version, 698 lines of them in one project. The programs and tests that kelp runs get the environment that kelp was started with. A kelp that `go build` made takes Go from the PATH.
- The go command runs with an allow-list of the process environment (PATH, HOME, the temporary directory, GOROOT, GOPATH, GOCACHE, GOCACHEPROG, GOMODCACHE) plus fixed values: `GOPROXY=off` (`kelp` never downloads modules; a missing one is an error that names what to run), `GOTOOLCHAIN=local`, `GOENV=off` (no `go env -w` settings), `GOFLAGS=` (empty), `GOWORK=off`, `GO111MODULE=on` and `CGO_ENABLED=0`. GOOS, GOARCH, GOARM, GOARM64 and GOAMD64 are passed on, so `GOOS=linux kelp check` checks a program for Linux anywhere; they are part of every key that covers Go packages.
- cgo is on when `go list -deps` finds a package outside the standard library with files that use C. CGO_ENABLED=0 in the environment keeps C out all the same, and so does another platform without CGO_ENABLED=1 or CC, as with the go command; CGO_ENABLED=1 alone turns nothing on in a program that needs no C. The question is asked only when a program imports such a package, and the answer is kept in the cache index. The variables that set a C compiler up (`CC`, `CGO_*`, `PKG_CONFIG*`, `NIX_*`, the macOS SDK) reach the go command only then.
- `kelp.facts` is checked on every run until it is right, and again when it or the Go side changes.
- `go build -buildvcs=false`: the generated packages are inside the user's repository, and stamping VCS information would run git on every build.
- A go build error located in generated code, directly or through a `//line` directive, is a compiler bug: E0006 at the Kelp location with the generated location as a related span and a note saying so. Other go build failures (a missing dependency, a broken go.mod) are E0011 with go's output.
- Programs started by `kelp run` and test binaries get the user's full environment, not the go command's.
- Go packages that only generated code imports are invisible to `go mod tidy` and `go mod vendor`, which skip `_kelp/`. Nix tells them, see "Projects and packages".
- Release builds and the programs that run tests and benchmarks are linked with `-s -w`, without the symbol table and the data for debuggers. A crash finds its place in the runtime's own table, which stays. Per-module builds never make either: their compile steps run with `-dwarf=false` and all their links with `-s -w`. That takes 40% off the archives and a third off a link, and Kelp promises no debugger. Only `kelp build` in development keeps both.
- **No build paths in a release.** Go writes the paths of source files and of its own directory into a program, and Nix installs whatever a program names: a hello of 2 MB came with 220 MB of Go. A release is built with `-trimpath`. That shortens only paths below a package's own directory, and `//line` directives lead out of it, so in a release they name the project's files as `/kelp/...` (`LineRoot` in internal/emit), as per-module builds do. A crash says `Main.kelp:6` either way; the Go stack of a panic says `/kelp/Main.kelp:6`, and `strings/strings.go:609` for Go's files. The link step of per-module builds runs Go's linker with an empty `GOROOT`, as `go build -trimpath` does. `checks.installed-programs` looks at what is installed with a program, and a release derivation that refers to Go or to Kelp fails.
- What a program still brings: the zone database and the tables of ports and media types that nixpkgs' Go reads at run time, 3 MB together, and its C libraries.

## Command line

- Flags may appear anywhere before `--`; for `run`, everything after the main file goes to the program, with or without `--`.
- `check`, `test` and `fmt` default to `.` when given no paths.
- `--json`, `--timings`, `--out`, `--no-cache` and `-C` are accepted by every command, before or after the command for `-C`.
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

## Go.erasing

- The go command that builds a program gets `GOEXPERIMENT=runtimesecret` when a module of `Std` or `Lib` in the program contains `.erasing` and the platform is Linux on x86-64 or ARM. Go then compiles its standard library again, once, into the same build cache. The importer's environment stays as it is: the experiment changes nothing the checker asks about.
- `nix/program.nix` decides the same way for a project as a whole, because every archive of a program must be compiled with the same experiments, and passes it to `compile-module` as `KELP_GOEXPERIMENT`.
- `rt/erase.go`: a failure or crash inside is caught inside and raised again outside, because a panic that passes through `secret.Do` loses its place. Only a result that is a `String` is copied out. Copying a Go value would make a second key that is never erased, and a text inside another value is erased like the rest once unused, which costs a little and changes nothing.

## kelp doc

- The argument is a full module path (`Std.Map`, `Lib.Sqlite`, `Users`); for a short standard-library name the error suggests `Std.`. Modules that ship with the compiler need no project.
- It parses and does not type-check: it needs no Go packages and works on a module whose bodies have errors.
- Order: the module's own documentation, its re-exports in import order, then declarations in source order. Re-exports show the declaring module's documentation and `// from M`.
- Signatures are the canonical layout of the formatter without function bodies, constant values and instance methods. `Std.Prelude` and `Std.Go` also list the types built into the compiler.
- An opaque type is `opaque type Name<params>` alone. Instances are listed by head, except those of a private class or type. A class's methods with a default are named in a `// with defaults:` line (`"defaults"` in JSON), since their bodies are not shown.
- A declaration that rests on `Go.pure` has a line `// trusted to be pure: <reason>` for each reason (`"trusted"` in JSON), its own uses and those of the declarations of its module that it names, directly or through others. It follows names, not scopes, so a local variable named like such a declaration counts too. What another module declares is shown there.
- `kelp doc --trusted` lists every use of `Go.pure` in `Std` and `Lib`, the only modules that can have one, or in one module: file, line, declaration and reason (`module`, `name`, `reason`, `file`, `line` in JSON).
- `--json` prints one object per line: `module`, `name`, `kind`, `signature`, `doc`, `defaults`, `trusted`, `from`, `file`, `line`.

## kelp highlight

- It takes one file and needs no project, as `kelp fmt`. It reports nothing about syntax errors and exits with 0: an editor asks for colours while code is half written.
- HTML is the default since it can be looked at; it brings its colours in a `style` element, light and dark. `--json` prints `kind`, `text`, `start` and `end` (byte offsets), `line` and `col`. Plain text between pieces is left out.
- Names are resolved in the one file, without its imports: which imported names are effects and classes is known for `Std` and `Lib` (`internal/highlight/names.go`, compared with the libraries by a test) and otherwise read from how the file uses them.

## kelp test

- `--filter` selects tests whose `Module.name` contains the string, case-sensitively. When none does, the command says so on stderr and exits 0.
- A test may take 30 seconds; `--timeout <duration>` changes it and `--timeout 0` removes it. A timed-out test fails. Go cannot stop a goroutine: a pure test is abandoned (it cannot affect the others); after a test with effects, the remaining tests run in a new process.
- Pure tests run `GOMAXPROCS` at a time. The others (those requiring `Go` or `Async`) run one at a time among themselves, while pure ones run.
- Results are not kept. Under Nix the tests of a module run again only when something the module depends on changed; a second cache in the driver, with keys of its own, would be another mechanism for the same thing. In the edit loop the selected tests simply run.

## Properties and `kelp bench`

- A run's seed is random, below 2^32, unless `--seed` states it. The checks of a flake take it from `testSeed`, 0 unless the project says otherwise, so a property gets new inputs from `kelp test` and from another `testSeed`.
- A property runs sizes from 0 to 100. Numbers are at most the size away from 0, one in ten being an edge (0, 1, -1, the smallest, the largest; for `Float` also NaN, the infinities and -0). Shrinking tries at most 5000 inputs.
- A benchmark is a function without parameters that requires `Bench`, and may also require `Go` and `Async`. Benchmarks run one at a time, in module then source order, with no timeout and no cache, in a development build. Each call of `Bench.measure` is a result; the second and later are named `name #2` and so on. A benchmark that never calls it fails.
- Times come from Go's `testing.Benchmark`, which only the generated runner imports. `--benchtime` is Go's: a duration, or a count as `100x`.
- The human output is one line per measurement with fixed units, `ns/run`, `B/run` and `allocs/run`, so that runs compare line by line.

## Wrapper libraries

- `lib/` is embedded in the compiler. `Lib.*` is reserved; a project module named `Lib` is allowed, as only `Lib.*` is. A wrapper imports only `Std.*` and `Lib.*` modules.
- `Lib.Internal.*` is what wrappers share. Only a wrapper may import it (E0002), and E0013 does not hold there: one wrapper could not pass a Go value to another otherwise. A Go module that it needs is reported at the project's import of the wrapper that uses it.
- The `go.mod` fragment of `lib/Lib/X.kelp` is `lib/Lib/X.go.mod` (`require` lines): a file called `go.mod` would make the directory a separate Go module that `go:embed` leaves out.
- The project's go.mod satisfies a requirement with that version or a newer one (E0012 otherwise, at the project's import of the wrapper). It is checked by `check` and every command that compiles.
- A Go type, in the sense of E0013, is a type of a Go package or one of `Std.Go`, anywhere in the visible declarations, instances and re-exports of a wrapper. The fields of opaque and private types are not visible. The `Go` effect is not a type.
- `driver.MainLib` replaces the embedded `lib/` in tests; end-to-end cases name a fixture with `"lib"`.

## Per-module builds

`kelp compile-module` (compilemodule.go, gosplit.go, gotool.go) and the Nix library (nix/program.nix, nix/steps.nix, nix/reduce.nix).

- **Interface and implementation are separate derivations.** An ordinary Nix derivation is rebuilt when any of its inputs is, whatever they produced, so importers must not have the module's source among theirs. They depend on the *api* derivation, which is made from the *reduced source*: the module without the bodies of its functions, cut out at evaluation time. The *impl* derivation has the whole source, and only the link step depends on it.
- **Generic functions are a third derivation**, *generic*. Go compiles them into those that call them, so an importer needs their bodies, but only one that calls them: a step gets the generic part of a module when its text has `Module.name` of one of its functions. With their bodies in the interface, an edit of a generic function in a program of 429 modules ran 105 steps; now it runs 10. A step whose code uses a generic function that it was not given fails and names it. A generic part names the generic parts that it was made with, and so does an interface, whose kept bodies may call some; steps find them from there.
- Content-addressed derivations were the alternative. They are an experimental Nix feature that every user and every cache would have to turn on, and they stop fewer rebuilds: the Go export data of a package holds positions and inlined bodies, so most edits change it. With the reduced source they could still stop the rebuild after a type's edit that reaches no further; nothing here would have to change to add them.
- **The Go package is split the same way.** The api package holds the types, the dictionaries and every function without type parameters, without a body; the package `<module>/generic` holds the functions with type parameters; the implementation, in the package `<module>/impl`, gives the bodies with `go:linkname`, as Go's runtime does for `sync`. Importers are compiled against the api package only, and the link step puts both in the program. Constants are computed on first use, so no package initialization depends on the order of the two. Functions keep their names in stack traces.
- The split works on what `emit.Module` wrote, so the emitter knows nothing of it, and `kelp build`, `kelp run` and `kelp test` cut the same file (`split.go`, below). A module goes through the driver's phases (a session whose other modules are known already), so diagnostics and code are the same; `TestModulesCompileAsInABuild` compares the code byte by byte.
- **Bodies that stay in the reduced source:** class defaults and the methods of instances for types with variables, because importers compile them in without naming them; the generic functions that those call; and a function on a cycle of calls with one that stays, because functions that call each other in tail position are compiled as one. The methods of an instance for a type without variables are left out when no method of a class of that name has type variables of its own (`classesOf`); the impl step compares that with what the checker says (`lostMethod`). The source of the generic part has the bodies of the generic functions too. "Calls" is read as "mentions the name of". What is kept by mistake costs rebuilds, never correctness.
- Instances that the compiler derived for a body are in no interface, so they are no part of the api package, as in `kelp build` (`hidden`). In one module they were most of its 28,000 lines.
- Kept bodies stay on their lines, so that a crash in one reports the right place; adding a line above one therefore rebuilds what it is compiled into. Their byte offsets, which only `--json` test results have, are those in the reduced source.
- The reduction relies on the canonical layout: exactly the lines that begin a declaration or a comment start in the first column. What does not look like it is kept whole. The impl step parses both sources and fails with E0015 unless the reduced one is the module minus bodies that may be left out, so a wrong reduction never gets into a program.
- In a module with instances for the types that derivation views others as (`Record`, `Field` and so on), the functions its instances call are kept too: their bodies are written out in the derived instances of other modules. For the same reason a module's session reads the reduced sources of its imports. The impl step fails if a body needed so was left out.
- A left-out body is written `Prelude.unreachable("")`, which has any type; the api step needs no mode of the checker.
- An error in a declaration is found by the api step, whose lines may differ from the file's; its diagnostics say so.
- A compiled archive is an output of its own that refers to no other, and neither does an impl output. The link step has all of them as inputs, and Nix goes through everything that each input refers to: when they referred to their imports, that took 80 seconds for 2,000 modules, and linking 2.
- A numbered name (`T_1`, `Impl_1`) belongs to one body and is never shared between the two parts: the numbers differ between the reduced source and the whole one.
- **Closures and `go:linkname`.** When Go inlines a function into another of its package, it names the closures inside after the function. If the function is linknamed the name has no package: `_.X_V_retry.func1`. Such symbols may be defined many times, and the linker keeps one without a word, so a module ran the closure of another module's function of the same name. The names in an implementation therefore hold the module (`implPrefix`). `-strictdups` of Go's linker does not help: it compares bytes, and the two function values differ only in a relocation. `modulesteps_test.go` builds modules whose names collide on purpose, written ones and random ones (`internal/randprog`), and looks at the names in the object files.
- `module.json` in an api output names the outputs of its direct imports. A derivation is given its direct inputs only and finds the rest by following them, which keeps evaluation proportional to the number of imports.
- **What a step is given** (nix/steps.nix). An api step gets the imports whose qualifier, listed names or, for a listed type, variants occur as a word in the reduced source; an impl step gets all imports of the module. Each input brings what its own interface was made from. Words in strings count too, since a string may hold code. A word too many costs rebuilds; a missing one is an error in the api step or, when the prelude or another import has the same name, in the impl step, which looks for the names of left-out imports (`lostImport`).
- Before, both steps got everything below the module. With 2,000 modules in 40 layers most of the time went to Nix looking through inputs that no step used, and any change of an interface went all the way up.
- Two things are visible without being mentioned, and are added: modules below with an instance for a Go type that lies neither with its class nor with its type, and, for a step that sees Go packages, the standard modules below, since Go's declarations may have their types (`Go.Error`). Which modules have such an instance is read off the source, where an alias counts as no type of the module's own; an api step that finds one it was not told of (`--foreign`) fails.
- A verdict of purity on Go code depends on all Go packages of the program. They are one input, of every step that may meet a Go value, so another verdict means another input. That includes modules that import `Std.Go` and no Go package, since the unnamed Go types there have methods too. In a program without Go packages such a step is told so (`--no-go-packages`); one that asks Go and was told nothing fails. What the form of a type tells is no question to Go and is not recorded (`ofForm` in internal/goimport/asked.go): Kelp's own channels are Go types, and a module that uses them depends on no Go package for it. When a program has errors, those come first and what the step lacked after them, since a mistake may ask what no right program would.
- The precision is that of modules. An importer that does not use the changed declaration has its implementation built again. Finer would mean one derivation per declaration, or interfaces compared by content, which needs content-addressed derivations.
- `nixsteps_test.go` holds the plan to `kelp build`: after random edits, right and wrong, in Kelp and in Go, of modules with colliding names, both find errors in the same programs and otherwise make programs that print the same. It also counts, on the synthetic codebase, that a step's inputs do not grow from 200 modules to 800 and which steps an edited signature changes. The check `per-module-edits` runs it with the real nix/steps.nix.
- Module packages have the import path `kelp/gen/...` instead of one inside the project's Go module, so that all programs share the standard library's derivations. A standard library module has no impl derivation: it changes only with the compiler. Wrapper libraries (`Lib.*`) are compiled per program, since they import its Go packages.
- Go's compiler and linker are run directly, with `-trimpath`: `go build` accepts no compiled packages. The link step passes what `go build` would: the GODEBUG default that follows from go.mod, `-buildmode=pie` on macOS, a build ID.
- The Go standard library is compiled once for everything, the Go packages of a program once per program. That step also asks the importer about them and keeps its cache, which the modules' steps read, so none of them runs `go list`. The checker looks at a program's Go packages together, so a new Go import rebuilds the modules that import Go packages, and no others.
- Whether a program needs cgo is found out while building. A program that imports Go packages from outside the standard library gets a C compiler and `cgoInputs` in the step that compiles them. That step keeps the environment for C in its output, and the links take it from there, so that no link sets up nixpkgs' shell environment, which took 0.15 s of each.
- **No binary cache is asked about a project's own steps** (`allowSubstitutes`). After an edit none has them, and asking took 0.7 s of a rebuild of 2.4 s. What every project shares is still fetched. A project that publishes its own steps sets `always-allow-substitutes`.
- **Evaluation uses several cores where Nix can.** Such a Nix evaluates the elements of what it writes as JSON side by side, so the modules are forced through `builtins.toJSON` (`ahead` in nix/steps.nix), as a list of zeros. Elsewhere this costs nothing. The steps of a module are the same for all programs and tests and are evaluated once.
- The cache of the importer in the go-packages output is made from inputs that cannot change, so the steps do not hash the Go sources again to see whether it holds (`Fixed`).
- Module derivations use `derivation` with the compiler as builder, not `mkDerivation`: no shell starts, and evaluation takes a fraction of the time.
- Import cycles and missing modules are reported by Nix at evaluation time, except by `check`, which needs no plan of the steps.
- **`check` is one step that checks the whole project from nothing**, and not a step that gathers what the modules' steps found. Checking without compiling Go is quick (0.05 s for 8,000 lines, 0.23 s for 91,000), an effect that is missing on the way through several modules needs all of them (`check.Way`), and steps that succeed with errors in them would have to be told from others everywhere.
- **`check` gets the modules as one text** (nix/sources.nix, `sourceFiles`), written into one store file, and reads it in memory. As a directory, Nix copied each file to the store and the step copied each again into a project that it could write to; the step also hashed the compiler and wrote a cache that nobody read. For 1,200 modules with 91,000 lines all that was a third of 1.6 s after an edit, and the check itself a fifth.
- What is known about unchanged modules is not given to `check`, though a project of 90,000 lines would seem to need it. The step takes 0.23 s for one, and `kelp check`, which has a cache, 0.15 s after an edit: at most 0.1 s could be saved, and what is known would have to come from more steps, most of which run again when an interface changes that many modules import.
- **Evaluation reads the imports from the beginning of a module** (`importsIn` in nix/reduce.nix), and the rest only for steps that need more. `check` needs only the names of the Go packages, and matching regular expressions against all of the text was more than half of the work.
- `check.results` and `test.<Module>.results` are steps of their own (`--report`), which do not fail. Were they what `check` and `test` read, a test that failed by chance would stay failed, because Nix keeps what succeeds.
- `test.<Module>.<test>` is the module's test step told to run one test. Tests get the seed `testSeed`, so a step gives the same whenever it runs.
- `bench.<Module>` is a program and no step: a measurement beside other builds, made once and kept, says little. It is a release build, as what is shipped.
- **Files that git does not know** are not seen by Nix, and an evaluation cannot tell. The errors about a missing module say so, and `nix fmt`, which runs in the working tree, lists such `.kelp` files.
- Tests are found by their header, `name[Test]()`. One whose requirement is an alias, or that has effects, is one of the module's `-other` tests, so none is missed. A pure test the scan found must exist in the compiled module. Tests run through the driver's runner, with its timeouts; those with effects run in a copy of the project, whose files they may read. The copy has no source of the project's modules: with them any edit ran every such test of the project again. Other `.kelp` files are in it, and a test that reads a module's source gets it through `testFiles`; one that fails because it is not there is told so.
- The facts of `kelp.facts` are checked once, with the program's Go packages, not in each module.
- The source of a module is carried inside its derivations (`passAsFile`), not in store files of their own, which Nix would write one by one.
- An `init` function goes where the variable it fills goes: a body can make the compiler derive an instance, whose dictionary then belongs to the implementation.
- The Go packages are those of the whole project, not of each program, so that its programs and tests share the modules that import Go packages. One consequence: if any module of the project uses cgo, all its programs that import Go packages are linked with C.
- `checks.per-module` builds every end-to-end case that runs a program or tests, `examples/http` and `tests/nix_modules` this way, and compares them with the output expected of `kelp run` and `kelp test`.

## What steps write to the disk

Nix runs many steps at once, and what they write meets on one disk. On a cheap one that is busy, a step that writes waits for minutes, however little it computes. So a step writes what it makes and no more.

- **Finished Go caches are read where they are.** Go wants to write to its cache, so a step that began with a finished one used to copy it: 225 MB for every release build, 508 MB and 5,301 files for every test of the compiler. Go can ask a program for its cache instead (`GOCACHEPROG`), and `nix/gocache` is one that looks in several directories and writes to the first alone. A tree of links would do too, but costs a write for each of the thousands of files.
- **The tests of a module are one step**, `kelp compile-module test`, which links them in memory and writes their results. There was a step that linked, whose binary went to the store (8 MB as a median, 55 at most: a gigabyte for a program with a hundred test modules), and one more for each pure test. It saved no run, because all of them depended on that one binary. Each step also costs a sandbox and entries in Nix's database. The names in `checks` stayed. A module that has pure tests as well as others runs the pure ones again when only a file of the project changed; that is the price. `checks.per-module` holds the number of steps.
- **What a step makes on the way lies in memory** (`internal/driver/scratch.go`): the generated Go code, the archive of a program's main package, the linker's files, and the copy of the project and the temporary folder that tests work in. A test that uses files or a database then waits for no disk: SQLite and git ask it to write for good at every step, and beside other writers one such test took 190 s in place of 13. On Linux that is `/dev/shm`, when it is there, large enough and allows programs to start; Nix gives every build one. `kelp test` does the same.

## The binary cache

- CI builds `packages.prebuilt` on every push to main, for each system, and pushes it to kelp.cachix.org (`.github/workflows/publish.yml`): the compiler, the protoc plugin, Go's standard library as archives and in the go command's own cache, the runtime, and the modules of `Std`. No project changes these, and a project's CI otherwise makes them again in every job. Go itself and the C toolchain are in the cache of nixpkgs.
- What is in the go command's cache spares every release derivation compiling the standard library. The rest of a release belongs to the project, and so do the wrapper libraries.
- The paths are those of Kelp's own nixpkgs. A project whose `kelp` input follows another nixpkgs builds them itself.
- A project names the cache in `nixConfig` of its flake, as the template does, and its CI passes `--accept-flake-config`.

## What stays beside Nix, for the edit loop

Nix pins, fetches, builds, caches results and makes shells. What `kelp` itself
still does is what an edit needs within a second, where evaluating a flake alone
takes longer:

- **The module cache** (`<out>/cache/index.json`): a rebuild after a one-line edit checks one module. Nix does the same per module in `nix build`.
- **The import cache** (`<out>/imports/`): without it every `kelp check` of a program with third-party Go packages would run the go command and analyse them again. It is in the project, in a directory named by the compiler's fingerprint; another compiler removes it and starts its own, so there is nothing to evict. The tests share one through `KELP_IMPORT_CACHE`.
- **The check of go.mod against wrapper libraries and packages** (E0012): Go would build with an older version of a module without a word, and Nix evaluates no version numbers. It is a comparison and a message that names `nix run .#deps`.
- **The key of the shipped data on the standard library** (`shippedKey`): not a check of who installed Go, but of cgo, the platform and experiments, which differ between programs in one shell.
- **`vendor.hash`**: Nix cannot fetch without it, and it cannot be computed from go.sum.

## Projects and packages

`kelp.lib.project` (nix/project.nix, nix/deps.nix) and packages.go.

- A flake says what it is as a package in `lib.kelpPackage`: its source, its packages and its C libraries. `lib` is an output Nix does not warn about.
- The shell tells `kelp` where the packages are in `KELP_PACKAGES`, a list of directories like `PATH`. Nothing else is needed: a package's name, modules and Go modules are read from the directory, in the same way by `kelp` and by the Nix library.
- Two versions of one package are an error that says to make one input follow the other; the same content reached by two ways is one package.
- A package is compiled with the project's compiler, whatever its own flake pins. Modules of a package that import no Go package give the same derivations in every project; the others depend on the project's Go packages.
- A package cannot import Go code of its own module (E0016), because the program's `go.mod` does not provide it.
- **Go's tools and Kelp's imports.** Nix reads the imports of every module while it evaluates, so `nix run .#deps` and the step that fetches the modules give them to `go mod tidy` and `go mod vendor` as a Go file that exists only in `-overlay`, in a directory of its own so that it meets no package of the project. The project holds no generated file for it.
- **Versions that wrappers and packages state** are added to go.mod as further `require` lines before `go mod tidy`: of two requirements of a module Go takes the newer, and tidy keeps one. A requirement that nothing imports is dropped by tidy, so E0012 asks only for modules that the wrapper or package imports from. A new module without a stated version gets the newest, as tidy does it. When tidy fails, go.mod is put back.
- `deps` marks go.sum and vendor.hash with `git add --intent-to-add`, because Nix sees no file that git does not know.
- **The hash of the Go modules.** go.sum pins the modules, but by a hash of the file list of each zip file, and Nix needs a hash of what it will write before it fetches anything; the one cannot be computed from the other. Of the honest ways, `nix run .#deps` writing `vendor.hash` was chosen: a file nobody edits, next to go.sum, which says the same. The derivation's name holds a hash of go.mod, go.sum and the imports, so that a `vendor.hash` left from before a change fails instead of giving the old modules. The other ways were a generated file with a hash per module, which only makes more to commit, and fetching while evaluating, which is import-from-derivation. A committed `vendor` directory needs no hash.
- Tests get files of other inputs through a variable and not in the project's directory, where they would look like part of it and could hide a file of the project.
- `checks.projects` runs `deps` on `tests/nix_deps` against a module proxy made on the spot, evaluates the flakes of `examples/todo`, `examples/greeting`, `examples/greeter` and `template` as a user would, builds all their checks and programs, and runs the edit loop with the shell's variables.

## Libraries

- `kelp build --library` writes to the directory it is given: the package there, and everything generated below `internal`. The caches stay in `<out>/library`. Its import path follows from the nearest `go.mod` above the directory, so a library can be built into another Go module.
- What is in the directory is replaced, so it must be new, empty, or hold a library made by `kelp` (E0017). A build that reports errors writes nothing there.
- The package is compiled at the end, in the Go module it is in, to find out there and then what that module lacks. With `--c` this needs a C compiler.
