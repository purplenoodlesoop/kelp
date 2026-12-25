# Driver decisions

Choices of `internal/driver`, `cmd/kelp`, `examples/`, `tests/` and the Nix
files that SPEC.md and doc/architecture.md leave open, one line each with
the reason. Same rules as `decisions.md`: this file describes the current
design only.

## Project and modules

- Paths on the command line are relative to the working directory, or to `-C dir` (as with `go -C` and `git -C`).
- A project is walked like Go's `./...`: names starting with `.` or `_`, `testdata`, `vendor` and nested Go modules are skipped; every other `.kelp` file below it is a module, and one whose path is not a module name is E0004.
- Module files are looked up with their exact spelling (a directory listing, not `stat`), so that on a case-insensitive file system `import Users.store` does not open `Users/Store.kelp` and `main.kelp` is no module `main`.
- A top-level directory or file named `Rt` in any letter case is E0004: its generated package would share `gen/rt` with the runtime on a case-insensitive file system.
- An import of a missing module, or a module on an import cycle, makes the module and everything depending on it "broken": it is parsed (its syntax errors are reported) but not checked, since its dependencies' interfaces do not exist. Modules elsewhere in the graph are checked in the same run.
- A cycle is reported once per strongly connected component, at the import in its alphabetically first module, as the shortest cycle through that module, with the other imports of the cycle as related spans.
- `import js` lines are neither module dependencies nor Go packages; the checker reports them.

## Pipeline

- A module with syntax errors gets its interface computed (dependents still need it) but its bodies are not checked and its interface diagnostics are dropped: what the parser discarded would only produce follow-up errors.
- When `check.Check` runs, `check.Interface`'s diagnostics for that module are dropped, as check.go documents they are repeated.
- After `check.Check` the driver compares the fingerprint of `Result.Interface` with that of `check.Interface`'s result and reports a mismatch as an internal error, because the steps of Nix rely on the two being equal.
- Every call into another package runs under `recover`: a panic becomes an E0009 diagnostic naming the phase, the module and the panicking function, and that module's dependents are skipped; other modules continue.
- `emit.Module` runs for every module checked without errors; `emit.Main`/`emit.TestMain`, the runtime and `go build` run only for an error-free program, and only then is something written.
- Parallelism is `GOMAXPROCS` workers for parsing, checking, emitting and formatting; interfaces run as a dependency-ordered DAG over the same number of workers.
- `go import` runs before the interface phase (signatures mention Go types) and loads the Go packages of the whole program at once: whether a package variable is ever written depends on all of them.
- Exit status 2 is used for internal compiler errors (E0009, E0700, and E0006, "go build rejected the generated code") as well as usage errors, so a compiler bug is never mistaken for an error in the user's program.

## Output layout

- The program entry and the test runner go to `gen/_main/` and `gen/_test/`, not the `gen/main/` and `gen/test/` that `emit.Main`/`emit.TestMain` name: on macOS and Windows file systems `gen/main` is the same directory as `gen/Main`, the package of the usual entry module `Main`, and the two packages would collide. A leading underscore cannot start a module directory. The driver rewrites the `Path` of those two files; their contents do not depend on their directory.
- A session that takes a project as a whole writes its Go code to `_kelp/gen/` in the project, since the generated packages belong to the project's Go module, whose `go.mod` supplies the others. The steps work in a copy of the project, so nobody meets that directory. What was there is deleted first.

## A program as a whole

- `Check`, `Build`, `Test` and `Emit` in driver.go make a program from nothing, all modules in one session and each as one Go package that the go command builds. No command and no development build by Nix does that: Kelp's tests hold the steps to it. It shares with them the phases of a session and nothing of what steps are about: what each is given, reduced sources, the split of a Go package, linking.
- There was a command line for this with a cache of its own, `kelp build` and others, for as long as an answer from Nix took much longer. Two ways to build are two sets of rules about what is made again, and one of them was always the less tested. Nix's steps do it now.
- `edits_test.go` has a program with a declaration of every kind, and the random edits that the tests of the steps use.
- A module above one with a wrong declaration is checked, for what is wrong in it as well, but not compiled to Go: the interface below has types that nobody knows.
- The checker reads other modules only through `iface.Reader`, which notes which modules it was asked about, and Go through `goimport.Asked`, which notes whether it was asked at all. A step that was given too little says so by them (`lacking`), and nothing has to be guessed from imports: a module that calls a method on a Go value of another module imports no Go package.
- An interface in memory is shared by the modules above it, so nobody may change one: a message that listed similar names once sorted the field names of a type in place.

## The go command

- The package of `kelp` brings the Go it was built with (nix/go.nix gives its place to the linker) and puts it before the PATH for what it starts itself, without GOROOT. With an older one found on the PATH, every import of a Go package was an error of its own as soon as `go.mod` asked for a newer version, 698 lines of them in one project. The tests and benchmarks that kelp runs get the environment that kelp was started with. A kelp that `go build` made takes Go from the PATH.
- The go command runs with an allow-list of the process environment (PATH, HOME, the temporary directory, GOROOT, GOPATH, GOCACHE, GOCACHEPROG, GOMODCACHE) plus fixed values: `GOPROXY=off` (`kelp` never downloads modules; a missing one is an error that names what to run), `GOTOOLCHAIN=local`, `GOENV=off` (no `go env -w` settings), `GOFLAGS=` (empty), `GOWORK=off`, `GO111MODULE=on` and `CGO_ENABLED=0`. GOOS, GOARCH, GOARM, GOARM64 and GOAMD64 are passed on, so a step that has GOOS=linux in its environment checks a program for Linux anywhere.
- cgo is on when `go list -deps` finds a package outside the standard library with files that use C. CGO_ENABLED=0 in the environment keeps C out all the same, and so does another platform without CGO_ENABLED=1 or CC, as with the go command; CGO_ENABLED=1 alone turns nothing on in a program that needs no C. The question is asked only when a program imports such a package. The variables that set a C compiler up (`CC`, `CGO_*`, `PKG_CONFIG*`, `NIX_*`, the macOS SDK) reach the go command only then.
- `go build -buildvcs=false`: a project may lie in a repository, and stamping VCS information would run git on every build.
- A go build error located in generated code, directly or through a `//line` directive, is a compiler bug: E0006 at the Kelp location with the generated location as a related span and a note saying so. Other go build failures (a missing dependency, a broken go.mod) are E0011 with go's output.
- Go packages that only generated code imports are invisible to `go mod tidy` and `go mod vendor`. Nix tells them, see "Projects and packages".
- Release builds and the programs that run tests and benchmarks are linked with `-s -w`, without the symbol table and the data for debuggers. A crash finds its place in the runtime's own table, which stays. Per-module builds never make either: their compile steps run with `-dwarf=false` and all their links with `-s -w`. That takes 40% off the archives and a third off a link, and Kelp promises no debugger.
- **No build paths in a release.** Go writes the paths of source files and of its own directory into a program, and Nix installs whatever a program names: a hello of 2 MB came with 220 MB of Go. A release is built with `-trimpath`. That shortens only paths below a package's own directory, and `//line` directives lead out of it, so in a release they name the project's files as `/kelp/...` (`LineRoot` in internal/emit), and those of Kelp's libraries as `/kelp/$std/...`, as per-module builds do. So a release is the same to the byte on every machine of a system. A crash says `Main.kelp:6` either way; the Go stack of a panic says `/kelp/Main.kelp:6`, and `strings/strings.go:609` for Go's files. The link step of per-module builds runs Go's linker with an empty `GOROOT`, as `go build -trimpath` does. `checks.installed-programs` looks at what is installed with a program, and a release derivation that refers to Go or to Kelp fails.
- **A release for another system** is the same derivation with GOOS and GOARCH of that system, on this one (`releaseFor` in nix/program.nix). It is named `.#cross.<system>.<program>` and lies in `legacyPackages`: `cross` is what nixpkgs calls this, the system stands before the program as in every output of a flake, and nothing evaluates it that does not ask for it. Releases alone, because the go command makes them from the sources; the steps of a development build would each be needed for the other system. C is refused rather than left out, or the program would differ from the one that is built there. `strip` is left out: it breaks the signature that Go puts on programs for Apple's processors.
- What a program still brings: the zone database and the tables of ports and media types that nixpkgs' Go reads at run time, 3 MB together, and its C libraries.

## Command line

- `kelp` formats and colours files, which editors and `nix fmt` ask for and which need no project, and has the steps for Nix. A command that was here before, such as `kelp check`, says in one sentence what does its work now, since agents and scripts know it.
- Flags may appear anywhere before `--`; `--json` and `-C` also before the command.
- `fmt` defaults to `.` when given no paths.
- Test results in the log of a step are followed by a `N passed, M failed` line.
- `kelp fmt` works without a project and lists the files it changed (`--check`: would change), one per line, or `{"file": ...}` objects with `--json`. It formats the result a second time and leaves the file alone, reporting E0009, if the output does not parse or is not a fixed point.

## Examples and end-to-end tests

- Each end-to-end case is a directory under `tests/` with `case.json` and the project's `.kelp` files; `steps/<n>/` holds files copied over the project before it is made again. Example cases point at `examples/<name>` with `"project"` instead of carrying sources.
- Diagnostics are compared by code, file, line, column and a message substring, in both formats; test results by module, name, purity, status, failing line and a message substring.
- Every case also formats a copy of its inputs twice (the second pass must change nothing); example projects must already be in the canonical layout.
- The http example vendors `github.com/google/uuid` in `examples/http/vendor/`, so the end-to-end check needs no network and no fixed-output derivation of its own; vendored code is exempt from gofmt checks.
- The e2e check is its own derivation (`checks.e2e`), so editing an example or a case does not rebuild the compiler package.

## Go.erasing

- The go command that builds a program gets `GOEXPERIMENT=runtimesecret` when a module of `Std` or `Lib` in the program contains `.erasing` and the platform is Linux on x86-64 or ARM. Go then compiles its standard library again, once, into the same build cache. The importer's environment stays as it is: the experiment changes nothing the checker asks about.
- `nix/program.nix` decides the same way for a project as a whole, because every archive of a program must be compiled with the same experiments, and passes it to `compile-module` as `KELP_GOEXPERIMENT`.
- `rt/erase.go`: a failure or crash inside is caught inside and raised again outside, because a panic that passes through `secret.Do` loses its place. Only a result that is a `String` is copied out. Copying a Go value would make a second key that is never erased, and a text inside another value is erased like the rest once unused, which costs a little and changes nothing.

## Documentation

- `kelp compile-module doc` writes `<Module>.txt` to read and `<Module>.jsonl` for programs, for every module of the project, of its packages, of `Std` and of `Lib`. Those that ship with the compiler need no project: the flake of Kelp has them as the package `doc`.
- It parses and does not type-check: it needs no Go packages and works on modules whose bodies have errors.
- Order: the module's own documentation, its re-exports in import order, then declarations in source order. Re-exports show the declaring module's documentation and `// from M`.
- Signatures are the canonical layout of the formatter without function bodies, constant values and instance methods. `Std.Prelude` and `Std.Go` also list the types built into the compiler.
- An opaque type is `opaque type Name<params>` alone. Instances are listed by head, except those of a private class or type. A class's methods with a default are named in a `// with defaults:` line (`"defaults"` in JSON), since their bodies are not shown.
- A declaration that rests on `Go.pure` has a line `// trusted to be pure: <reason>` for each reason (`"trusted"` in JSON), its own uses and those of the declarations of its module that it names, directly or through others. It follows names, not scopes, so a local variable named like such a declaration counts too. What another module declares is shown there.
- `trusted.txt` lists every use of `Go.pure` in `Std` and `Lib`, the only modules that can have one: file, line, declaration and reason (`module`, `name`, `reason`, `file`, `line` in `trusted.jsonl`).
- `<Module>.jsonl` has one object per line: `module`, `name`, `kind`, `signature`, `doc`, `defaults`, `trusted`, `from`, `file`, `line`.

## kelp highlight

- It takes one file and needs no project, as `kelp fmt`. It reports nothing about syntax errors and exits with 0: an editor asks for colours while code is half written.
- HTML is the default since it can be looked at; it brings its colours in a `style` element, light and dark. `--json` prints `kind`, `text`, `start` and `end` (byte offsets), `line` and `col`. Plain text between pieces is left out.
- Names are resolved in the one file, without its imports: which imported names are effects and classes is known for `Std` and `Lib` (`internal/highlight/names.go`, compared with the libraries by a test) and otherwise read from how the file uses them.

## Tests

- A step runs the tests of a module, or those that are named. Which ones there are is known before anything is built, so a name that is none is an error of evaluation.
- A test may take 30 seconds; `testTimeout` changes it and `"0"` removes it. A timed-out test fails. Go cannot stop a goroutine: a pure test is abandoned (it cannot affect the others); after a test with effects, the remaining tests run in a new process.
- Pure tests run `GOMAXPROCS` at a time. The others (those requiring `Go` or `Async`) run one at a time among themselves, while pure ones run.
- A step that is asked to end asks the test binary to end, which stops the programs that it started. The binary also ends when the step is killed: it holds a pipe that only the step has the other end of (`rt/parent_unix.go`).

## Properties and benchmarks

- The seed of a property comes from `testSeed`, 0 unless the project says otherwise, so a step gives the same whenever it runs and another `testSeed` gives new inputs. A failure names it. A test binary that is not told a seed takes a random one below 2^32.
- A property runs sizes from 0 to 100. Numbers are at most the size away from 0, one in ten being an edge (0, 1, -1, the smallest, the largest; for `Float` also NaN, the infinities and -0). Shrinking tries at most 5000 inputs.
- A benchmark is a function without parameters that requires `Bench`, and may also require `Go` and `Async`. The benchmarks of a module run one at a time, in source order, with no timeout, in a release build. Each call of `Bench.measure` is a result; the second and later are named `name #2` and so on. A benchmark that never calls it fails.
- Times come from Go's `testing.Benchmark`, which only the generated runner imports. `--benchtime` is Go's: a duration, or a count as `100x`.
- The human output is one line per measurement with fixed units, `ns/run`, `B/run` and `allocs/run`, so that runs compare line by line.

## Wrapper libraries

- `lib/` is embedded in the compiler. `Lib.*` is reserved; a project module named `Lib` is allowed, as only `Lib.*` is. A wrapper imports only `Std.*` and `Lib.*` modules.
- `Lib.Internal.*` is what wrappers share. Only a wrapper may import it (E0002), and E0013 does not hold there: one wrapper could not pass a Go value to another otherwise. A Go module that it needs is reported at the project's import of the wrapper that uses it.
- The `go.mod` fragment of `lib/Lib/X.kelp` is `lib/Lib/X.go.mod` (`require` lines): a file called `go.mod` would make the directory a separate Go module that `go:embed` leaves out.
- The project's go.mod satisfies a requirement with that version or a newer one (E0012 otherwise, at the project's import of the wrapper). It is checked by `check` and every step that compiles a module.
- A Go type, in the sense of E0013, is a type of a Go package or one of `Std.Go`, anywhere in the visible declarations, instances and re-exports of a wrapper. The fields of opaque and private types are not visible. The `Go` effect is not a type.
- `driver.MainLib`, or `LibFS` of the options, replaces the embedded `lib/` in tests; end-to-end cases name a fixture with `"lib"`.

## Per-module builds

`kelp compile-module` (compilemodule.go, gosplit.go, gotool.go) and the Nix library (nix/program.nix, nix/steps.nix, nix/reduce.nix).

- **Interface and implementation are separate derivations.** An ordinary Nix derivation is rebuilt when any of its inputs is, whatever they produced, so importers must not have the module's source among theirs. They depend on the *api* derivation, which is made from the *reduced source*: the module without the bodies of its functions, cut out at evaluation time. The *impl* derivation has the whole source, and only the link step depends on it.
- **Generic functions are a third derivation**, *generic*. Go compiles them into those that call them, so an importer needs their bodies, but only one that calls them: a step gets the generic part of a module when its text has `Module.name` of one of its functions. With their bodies in the interface, an edit of a generic function in a program of 429 modules ran 105 steps; now it runs 10. A step whose code uses a generic function that it was not given fails and names it. A generic part names the generic parts that it was made with, and so does an interface, whose kept bodies may call some; steps find them from there.
- What that costs in a build from nothing: in a program of 165 modules, 33 of them with a generic function apart, 358 steps instead of 325, and 9.8 s instead of 9.0. That is 24 ms for each such module.
- Content-addressed derivations were the alternative. They are an experimental Nix feature that every user and every cache would have to turn on, and they stop fewer rebuilds: the Go export data of a package holds positions and inlined bodies, so most edits change it. With the reduced source they could still stop the rebuild after a type's edit that reaches no further; nothing here would have to change to add them.
- **The Go package is split the same way.** The api package holds the types, the dictionaries and every function without type parameters, without a body; the package `<module>/generic` holds the functions with type parameters; the implementation, in the package `<module>/impl`, gives the bodies with `go:linkname`, as Go's runtime does for `sync`. Importers are compiled against the api package only, and the link step puts both in the program. Constants are computed on first use, so no package initialization depends on the order of the two. Functions keep their names in stack traces.
- The split works on what `emit.Module` wrote, so the emitter knows nothing of it. A module goes through the driver's phases (a session whose other modules are known already), so diagnostics and code are the same; `TestModulesCompileAsInABuild` compares the code byte by byte.
- **Bodies that stay in the reduced source:** class defaults and the methods of instances for types with variables, because importers compile them in without naming them; the generic functions that those call; and a function on a cycle of calls with one that stays, because functions that call each other in tail position are compiled as one. The methods of an instance for a type without variables are left out when no method of a class of that name has type variables of its own (`classesOf`); the impl step compares that with what the checker says (`lostMethod`). The source of the generic part has the bodies of the generic functions too. "Calls" is read as "mentions the name of". What is kept by mistake costs rebuilds, never correctness.
- Instances that the compiler derived for a body are in no interface, so they are no part of the api package (`hidden`). In one module they were most of its 28,000 lines.
- Kept bodies stay on their lines, so that a crash in one reports the right place; adding a line above one therefore rebuilds what it is compiled into. Their byte offsets, which only `results.jsonl` has, are those in the reduced source.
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
- A verdict of purity on Go code depends on all Go packages of the program. They are one input, of every step that may meet a Go value, so another verdict means another input. That includes modules that import `Std.Go` and no Go package, since the unnamed Go types there have methods too. In a program without Go packages such a step is told so (`--no-go-packages`); one that asks Go and was told nothing fails. What the form of a type tells is no question to Go and is not recorded (internal/goimport/asked.go): Kelp's own channels are Go types, and a module that uses them depends on no Go package for it. When a program has errors, those come first and what the step lacked after them, since a mistake may ask what no right program would.
- The precision is that of modules. An importer that does not use the changed declaration has its implementation built again. Finer would mean one derivation per declaration, or interfaces compared by content, which needs content-addressed derivations.
- `nixsteps_test.go` holds the plan to a build from nothing: after random edits, right and wrong, in Kelp and in Go, of modules with colliding names, both find errors in the same programs and otherwise make programs that print the same. It also counts, on the synthetic codebase, that a step's inputs do not grow from 200 modules to 800 and which steps an edited signature changes. The check `per-module-edits` runs it with the real nix/steps.nix.
- Module packages have the import path `kelp/gen/...` instead of one inside the project's Go module, so that all programs share the standard library's derivations. A standard library module has no impl derivation: it changes only with the compiler. Wrapper libraries (`Lib.*`) are compiled per program, since they import its Go packages.
- Go's compiler and linker are run directly, with `-trimpath`: `go build` accepts no compiled packages. The link step passes what `go build` would: the GODEBUG default that follows from go.mod, `-buildmode=pie` on macOS, a build ID.
- The runtime step writes down where the compiler and the linker are (`tools`), since `go tool` takes 9 ms to start one. The GODEBUG default has a step of its own, which depends on `go.mod` alone: asking `go list` for it took a third of the link step of a small program after every edit.
- The Go standard library is compiled once for everything, the Go packages of a program once per program. That step also asks the importer about them and keeps its cache, which the modules' steps read, so none of them runs `go list`. The checker looks at a program's Go packages together, so a new Go import rebuilds the modules that import Go packages, and no others.
- Whether a program needs cgo is found out while building. A program that imports Go packages from outside the standard library gets a C compiler and `cgoInputs` in the step that compiles them. That step keeps the environment for C in its output, and the links take it from there, so that no link sets up nixpkgs' shell environment, which took 0.15 s of each.
- **No binary cache is asked about a project's own steps** (`allowSubstitutes`). After an edit none has them, and asking took 0.7 s of a rebuild of 2.4 s. What every project shares is still fetched. A project that publishes its own steps sets `always-allow-substitutes`.
- **Evaluation uses several cores where Nix can.** Such a Nix evaluates the elements of what it writes as JSON side by side, so the modules are forced through `builtins.toJSON` (`ahead` in nix/steps.nix), as a list of zeros. Elsewhere this costs nothing. The steps of a module are the same for all programs and tests and are evaluated once.
- **An edit of a body through `nix build`, against `kelp build`**, which was a command with a cache of its own, medians of seven on an Apple laptop at rest, with an evaluator that stays: 0.8 s and 0.3 s with 165 modules, 2.7 s and 2.2 s in a program of 423 modules and 86,000 lines, 2.3 s and 1.1 s with 1,340 small modules. An evaluator that keeps nothing adds 0.3 to 0.4 s. What is left grows with the number of modules and not with their size: the evaluation plans every step again (about 0.7 s for 1,340 modules), and Nix looks at each input of the link step.
- The cache of the importer in the go-packages output is made from inputs that cannot change, so the steps do not hash the Go sources again to see whether it holds (`Fixed`).
- Module derivations use `derivation` with the compiler as builder, not `mkDerivation`: no shell starts, and evaluation takes a fraction of the time.
- Import cycles and missing modules are reported by Nix at evaluation time, except by `check`, which needs no plan of the steps.
- **`check` is one step that checks the whole project from nothing**, and not a step that gathers what the modules' steps found. Checking without compiling Go is quick (0.05 s for 8,000 lines, 0.23 s for 91,000), an effect that is missing on the way through several modules needs all of them (`check.Way`), and steps that succeed with errors in them would have to be told from others everywhere.
- **`check` gets the modules as one text** (nix/sources.nix, `sourceFiles`), written into one store file, and reads it in memory. As a directory, Nix copied each file to the store and the step copied each again into a project that it could write to; the step also hashed the compiler and wrote a cache that nobody read. For 1,200 modules with 91,000 lines all that was a third of 1.6 s after an edit, and the check itself a fifth.
- **What is known about the modules of the compiler is given to `check`** by a step of its own, `known`, which checks those of `Std` and `Lib` that the project reaches and writes down the interfaces of those without errors. It runs again when the Go packages change or another such module is imported, and not after other edits. The check takes them as they are, as the steps of modules take each other's interfaces: they follow from the compiler and the Go packages, and both are its inputs too.
- **What is known about the project's own modules is not.** This was built and measured, in a project of 86,000 lines and 423 modules: one step that finds the interfaces from the reduced sources, 4 or 8 that check a part of the modules each, and the check, which takes what those found. After an edit of a body these steps take 0.2 to 0.3 s together instead of 0.4, but 0.8 to 0.9 s after a new function in a module that many import, since all of them run again; and the evaluation has to reduce all sources, which the check needs for nothing else.
- What a check step finds out about a module goes when the module is checked. Fresh memory is the largest part of the step's time: the system has to clear 1 GB of it.
- **Evaluation reads the imports from the beginning of a module** (`importsIn` in nix/reduce.nix), and the rest only for steps that need more. `check` needs only the names of the Go packages, and matching regular expressions against all of the text was more than half of the work.
- **What is wanted of a test stands before the module**, `test.results.<Module>` and `test.release.<Module>`, each with `.<test>` after it. Without a module, each of `test`, `test.results`, `test.release` and `test.release.results` is of all modules. Modules begin with a capital letter, so neither can be taken for one. After the module, as `test.<Module>.results` was, a test called `results` had been hidden without a word. A test also comes before the attribute of the same name that a derivation has, such as `name`; only one called `type` cannot be run by itself.
- **Release tests** are two steps: the go command makes the binary of the whole program, as for `bench`, and `run-tests` runs it with the same flags as development tests have. `test.release` has the tests of all modules in one binary: a release build optimizes the program as a whole, so one for each module does most of the work again and again. In a synthetic program of 1,200 modules, 600 of them with tests, the one build took 3.2 s and 540 MB on an Apple laptop, and that of a single module of an upper layer 1.3 s and 310 MB. They are no checks, since the two builds agree by the compiler's work and not by the project's.
- **Each module's tests run in a process of their own**, with a copy of the project of their own, though the binary has those of all: a crash that ends the process, such as a stack overflow, costs no other module its results, as when each module is a step. Modules with effects run one after another, as tests with effects do inside of one. A test that had no chance to end is a failed one in the results.
- **The temporary folder of a module's tests** is `t`, or the next such name that is free, in the directory of the build. macOS takes 103 bytes for the path of a Unix socket, of which that directory has 40: a test had no room for a folder and a socket with a name that nobody can guess.
- `test` for all modules joins the results of the steps that there are and builds nothing of its own.
- `check.results` and `test.results.<Module>` are steps of their own (`--report`), which do not fail. Were they what `check` and `test` read, a test that failed by chance would stay failed, because Nix keeps what succeeds.
- `test.<Module>.<test>` is the module's test step told to run one test. Tests get the seed `testSeed`, so a step gives the same whenever it runs.
- `bench.<Module>` is a program and no step: a measurement beside other builds, made once and kept, says little. It is a release build, as what is shipped.
- **Files that git does not know** are not seen by Nix, and an evaluation cannot tell. The errors about a missing module say so, and `nix fmt`, which runs in the working tree, lists such `.kelp` files.
- Tests are found by their header, `name[Test]()`. One whose requirement is an alias, or that has effects, is one of the module's `-other` tests, so none is missed. A pure test the scan found must exist in the compiled module. Tests run through the driver's runner, with its timeouts; those with effects run in a copy of the project, whose files they may read. The copy has no source of the project's modules: with them any edit ran every such test of the project again. Other `.kelp` files are in it, and a test that reads a module's source gets it through `testFiles`; one that fails because it is not there is told so.
- The facts of `kelp.facts` are checked once, with the program's Go packages, not in each module.
- **What is wrong with the Go packages is written down and not a failure of the step that compiles them** (goerrors.go): wrong facts, a package that is not there, not in go.mod or not in `vendor`, one that does not compile, C code or a header that is wrong. `check` reports it at the `import go` line among the other errors. All steps of a program get the packages from another step, `go-checked`, which fails then. Nix keeps what a step that succeeds has written, so only what follows from the project is: when the disk is full, a tool crashes or the go command says something unknown, the step fails.
- A function in a Go package that does not compile is an error of `check` alone. A check without Nix reads the declarations of Go packages and compiles none.
- Two things still end a check before it begins. When `vendor.hash` is missing or not that of the packages that are imported from the modules in go.mod, Nix cannot fetch them and can write nothing down in their place; "nix run .#deps" is what helps. An import that go.mod has no module for does not change what is fetched, so it is not one of these. The other is a C library that is only missed when a program is linked, which no check does.
- The source of a module is carried inside its derivations (`passAsFile`), not in store files of their own, which Nix would write one by one.
- An `init` function goes where the variable it fills goes: a body can make the compiler derive an instance, whose dictionary then belongs to the implementation.
- The Go packages are those of the whole project, not of each program, so that its programs and tests share the modules that import Go packages. One consequence: if any module of the project uses cgo, all its programs that import Go packages are linked with C.
- `checks.per-module` builds every end-to-end case that runs a program or tests, `examples/http` and `tests/nix_modules` this way, and compares them with what the end-to-end cases expect.

## What steps write to the disk

Nix runs many steps at once, and what they write meets on one disk. On a cheap one that is busy, a step that writes waits for minutes, however little it computes. So a step writes what it makes and no more.

- **Finished Go caches are read where they are.** Go wants to write to its cache, so a step that began with a finished one used to copy it: 225 MB for every release build, 508 MB and 5,301 files for every test of the compiler. Go can ask a program for its cache instead (`GOCACHEPROG`), and `nix/gocache` is one that looks in several directories and writes to the first alone. A tree of links would do too, but costs a write for each of the thousands of files.
- **The tests of a module are one step**, `kelp compile-module test`, which links them in memory and writes their results. There was a step that linked, whose binary went to the store (8 MB as a median, 55 at most: a gigabyte for a program with a hundred test modules), and one more for each pure test. It saved no run, because all of them depended on that one binary. Each step also costs a sandbox and entries in Nix's database. The names in `checks` stayed. A module that has pure tests as well as others runs the pure ones again when only a file of the project changed; that is the price. `checks.per-module` holds the number of steps.
- **What a step makes on the way lies in memory** (`internal/driver/scratch_linux.go`): the generated Go code, the archive of a program's main package, the linker's files, and the copy of the project and the temporary folder that tests work in. A test that uses files or a database then waits for no disk: SQLite and git ask it to write for good at every step, and beside other writers one such test took 190 s in place of 13. On Linux that is `/dev/shm`, when it is there, large enough and allows programs to start; Nix gives every build one. The steps that compile Go packages which may use C, those of a project included, stay on the disk: Nix's C compiler passes over a directory of headers that is neither in the store nor in that of the build (`badPath` in nixpkgs), without a word, and then finds no `filter.h`.

## The binary cache

- CI builds `packages.prebuilt` on every push to main, for each system, and pushes it to kelp.cachix.org (`.github/workflows/publish.yml`): the compiler, the protoc plugin, Go's standard library as archives and in the go command's own cache, the runtime, and the modules of `Std`. No project changes these, and a project's CI otherwise makes them again in every job. Go itself and the C toolchain are in the cache of nixpkgs.
- What is in the go command's cache spares every release derivation compiling the standard library. The rest of a release belongs to the project, and so do the wrapper libraries.
- The paths are those of Kelp's own nixpkgs. A project whose `kelp` input follows another nixpkgs builds them itself.
- A project names the cache in `nixConfig` of its flake, as the template does, and its CI passes `--accept-flake-config`.

## What stays beside Nix

Nix pins, fetches, builds, caches results and makes shells. Some things Kelp does
itself all the same:

- **The check of go.mod against wrapper libraries and packages** (E0012): Go would build with an older version of a module without a word, and Nix evaluates no version numbers. It is a comparison and a message that names `nix run .#deps`.
- **The key of the shipped data on the standard library** (`shippedKey`): not a check of who installed Go, but of cgo, the platform and experiments, which differ between programs.
- **`vendor.hash`**: Nix cannot fetch without it, and it cannot be computed from go.sum.

## Projects and packages

`kelp.lib.project` (nix/project.nix, nix/deps.nix) and packages.go.

- A flake says what it is as a package in `lib.kelpPackage`: its source, its packages and its C libraries. `lib` is an output Nix does not warn about.
- A step that takes the project as a whole finds the packages through `KELP_PACKAGES`, a list of directories like `PATH`. Nothing else is needed: a package's name, modules and Go modules are read from the directory, in the same way by `kelp` and by the Nix library.
- Two versions of one package are an error that says to make one input follow the other; the same content reached by two ways is one package.
- A package is compiled with the project's compiler, whatever its own flake pins. Modules of a package that import no Go package give the same derivations in every project; the others depend on the project's Go packages.
- A package cannot import Go code of its own module (E0016), because the program's `go.mod` does not provide it.
- **Go's tools and Kelp's imports.** Nix reads the imports of every module while it evaluates, so `nix run .#deps` and the step that fetches the modules give them to `go mod tidy` and `go mod vendor` as a Go file that exists only in `-overlay`, in a directory of its own so that it meets no package of the project. The project holds no generated file for it.
- **Versions that wrappers and packages state** are added to go.mod as further `require` lines before `go mod tidy`: of two requirements of a module Go takes the newer, and tidy keeps one. A requirement that nothing imports is dropped by tidy, so E0012 asks only for modules that the wrapper or package imports from. A new module without a stated version gets the newest, as tidy does it. When tidy fails, go.mod is put back.
- `deps` marks go.sum and vendor.hash with `git add --intent-to-add`, because Nix sees no file that git does not know.
- **The hash of the Go modules.** go.sum pins the modules, but by a hash of the file list of each zip file, and Nix needs a hash of what it will write before it fetches anything; the one cannot be computed from the other. Of the honest ways, `nix run .#deps` writing `vendor.hash` was chosen: a file nobody edits, next to go.sum, which says the same. The derivation's name holds a hash of go.mod, go.sum and the imports, so that a `vendor.hash` left from before a change fails instead of giving the old modules. The other ways were a generated file with a hash per module, which only makes more to commit, and fetching while evaluating, which is import-from-derivation. A committed `vendor` directory needs no hash.
- Tests get files of other inputs through a variable and not in the project's directory, where they would look like part of it and could hide a file of the project.
- `checks.projects` runs `deps` on `tests/nix_deps` against a module proxy made on the spot, evaluates the flakes of `examples/todo`, `examples/greeting`, `examples/greeter` and `template` as a user would, and builds all their checks and programs.

## Libraries

- A library is a package of the flake (`libraries` in nix/project.nix), made by one step, `kelp compile-module library`: the Go package, with everything generated below `internal`.
- **The output is the directory of the package and not a Go module.** Its generated code imports the project's own Go packages, which are in the project's module, so it has to be in that module too, and has the import path of a place there. `nix build --out-link` makes that place a symbolic link, which the go command follows for a package that is imported.
- For another Go module `path` states the import path. The package is compiled all the same in the project's module, where the packages it uses are, and then its own import paths are changed. What the other module does not require, its build says.
- The project may hold the library from before, as a link or committed. It is left out, and anything else with that name is an error (E0017).
- The package is compiled at the end. With `c` this needs a C compiler.
