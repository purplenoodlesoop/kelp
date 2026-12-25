---
name: kelp-contributing
description: How to change Kelp itself - the compiler, the runtime, the standard library, the wrapper libraries or these skills. Use it whenever working in the Kelp repository, fixing a compiler bug or internal compiler error (E0009), adding a standard-library module or native, sending a wrapper library upstream, or reporting a problem with the language.
---

# Contributing to Kelp

Repository: `github.com/purplenoodlesoop/kelp`.

## Read first

- `doc/status.md`: what works, what is next.
- `SPEC.md`: the contract. Read the section you implement.
- `doc/architecture.md`: pipeline, package boundaries, conventions, natives,
  testing.

## Two rules

- **The spec is the contract.** Build what it says. Where it is silent or
  contradicts itself, do not guess and do not decide: open an issue with the
  question and what each answer would take. A language change is an issue
  first; the owner decides.
- **No limitation without approval.** No "unsupported" or "not yet" enters the
  code, the spec or a pull request unless the owner approved it (`SPEC.md`
  section 14).

## Layout

| Path | What |
|---|---|
| `cmd/kelp`, `internal/driver` | the CLI, module graph, the steps of a build |
| `internal/syntax`, `internal/check`, `internal/types` | parser, formatter, checker |
| `internal/goimport` | Go packages to Kelp types |
| `internal/highlight` | what every part of a file is, for colours |
| `internal/emit`, `rt/` | code generation, runtime and natives |
| `std/Std/` | the standard library, in Kelp |
| `doc/std-api/` | its approved API |
| `lib/Lib/` | wrapper libraries |
| `nix/`, `template/` | `kelp.lib.project`, and what `nix flake init` gives |
| `tests/` | end-to-end cases |
| `skills/` | these skills |

## Commands

Go is not installed globally; use the flake's shell.

```sh
nix develop -c go test ./...              # every test, end-to-end included
nix develop -c go test ./tests -update    # rewrite case.json expectations; read the diff
nix develop -c go run ./cmd/kelp fmt std lib examples
nix flake check                           # the gate: build, tests, formatting
```

After a change to any `.kelp` file, `go test ./internal/highlight -update` writes what
the website's highlighter is tested with (`doc/highlighting.md`).
No line of `std` is longer than 100 characters, comments too, which `kelp fmt` leaves as they
are: `go test ./internal/syntax` finds those that are.

One end-to-end case is `go test ./tests -run 'TestEndToEnd/<name>$'`. The library is
embedded in the compiler: after a change in `std/` or `lib/`, build `kelp` again
before you try it, as `nix run ./examples/todo --override-input kelp .` does. `nix flake check` only sees files git tracks. The README is the project's public
status: a merge that changes what works updates its table and date.

## A compiler bug

Reduce it to a small program, add a case `tests/<name>/` with `Main.kelp` and
`case.json` that fails, fix it, keep the case. An internal compiler error
(E0009) is always a bug.

`case.json` states a command and what it must produce:

```json
{ "command": "test", "want": { "exit": 0, "diagnostics": [] } }
```

Run `go test ./tests -update` to fill in the results, then read them: it also
records a failing test.

`case.json` holds the code, the place and the message of an error, not its notes
and fixes. Those are tested beside the checker, in `internal/check/testdata/` (golden
files, `-update` again) and `TestFixes`.

## The standard library

`std/Std/<Module>.kelp` declares exactly what `doc/std-api/<Module>.kelp` has,
signature and documentation word for word (`TestStdFollowsItsAPI`); changing
the API needs the owner's approval. Write as much as possible in Kelp. Where Go
does the job, add a native: a declaration without a body, private with `_`
unless the API names it, implemented in `rt/<module>.go` as
`N_Std_<Module>_<name>`. Natives take no class dictionaries and take and return
only built-in types, tuples, records, functions and Go types. Never write by
hand what Go's standard library has.

Outside the standard library a declaration without a body is an error:

```kelp error=E0205
Int length(String text)
```

Each module is tested by `tests/std_<module>/`: every promise in its
documentation and every edge (empty, out of range, negative, non-ASCII,
extremes, NaN). A promised crash is a `run` case in
`tests/std_<module>_crash/`.

## Messages

What a message says is the first thing a newcomer reads of the language, and mostly an agent
does. `internal/check/testdata/catalogue` shows each as it is printed (`doc/architecture.md`,
"Diagnostics").

- One mistake, one error: the cause, not what follows from it.
- A note says what to write, in the words of the program, not what is forbidden.
- A fix is offered only when it works. `check.Way` tries those of the checker; a parser's
  fix has a program in the catalogue. Where it is not known what is meant, there is a note
  and no fix.
- What several functions or modules need is told at once, with one fix for all of it.
- A changed message gets a case of its own, `tests/err_<name>/`, whose steps apply the fix
  and end green.

## These skills

Their reader is an agent that has never seen Kelp. A `SKILL.md` has what every task needs, in
at most 8 KB; a reference has the answer to one question, is named by that question in the
table of its `SKILL.md`, can be read alone, and has at most 10.5 KB. `TestSkillsAreShort`
holds both. What is said in one page is not said again in another.

Every ```` ```kelp ```` block is compiled and tested by `tests/skills_test.go`;
its comment explains the forms (`g/Name.kelp` for several modules,
`error=E0300` for code that must be rejected,
`from=lib/Lib/X.kelp` for a piece of a library). When a feature lands, change the
skills in the same pull request, and write only what works. A new module of `Std` is
listed in `skills/kelp/references/library.md` and one of `Lib` in
`skills/kelp-wrappers/SKILL.md`; the tests ask for it.

## Before a pull request

`nix flake check` is green; no personal names, addresses, home paths or secrets
in files or commits; one topic per commit; say what you did not do.
