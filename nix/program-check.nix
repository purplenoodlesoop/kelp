# Builds the end-to-end cases, the examples and tests/nix_modules with
# program.nix and compares what they print with what the cases expect, which the
# end-to-end tests hold whole builds to: both builds must agree.
{ pkgs, kelp }:
let
  inherit (pkgs) lib;
  build = import ./program.nix { inherit pkgs kelp; };
  # The program Main of a project, with the project's tests.
  mainOf =
    src:
    let
      project = build {
        inherit src;
        name = "main";
        mains.main = "Main";
      };
    in
    project.development.main // { inherit (project) checks check doc; };
  # What the importers of a module depend on.
  interface =
    text:
    (import ./reduce.nix { inherit lib; } text).interface {
      variants = _: [ ];
      simple = _: true;
      methods = _: [ ];
    };

  tests = ../tests;
  examples = ../examples;
  allCases = lib.pipe (builtins.readDir tests) [
    (lib.filterAttrs (
      name: type: type == "directory" && builtins.pathExists (tests + "/${name}/case.json")
    ))
    builtins.attrNames
    (map (name: lib.importJSON (tests + "/${name}/case.json") // { inherit name; }))
    (builtins.filter (c: !(c ? serve) && !(c ? steps) && !(c ? lib) && !(c ? gomod)))
  ];
  inherit (lib.partition (c: (c.want.diagnostics or [ ]) == [ ]) allCases) right wrong;
  cases = right;
  refused = builtins.filter (c: c.command == "check") wrong;

  argsOf = case: case.args or [ "Main.kelp" ];
  # The arguments of the program, with or without "--" before them.
  programArgs =
    case:
    let
      rest = lib.tail (argsOf case);
    in
    if rest != [ ] && lib.head rest == "--" then lib.tail rest else rest;
  srcOf =
    case:
    if case ? project then
      examples + "/${lib.removePrefix "examples/" case.project}"
    else
      tests + "/${case.name}";

  programFor =
    case:
    build (
      {
        src = srcOf case;
        inherit (case) name;
        mains = lib.optionalAttrs (case.command == "run") {
          program = lib.replaceStrings [ "/" ".kelp" ] [ "." "" ] (lib.head (argsOf case));
        };
      }
      // lib.optionalAttrs (!(case ? project)) {
        # As the end-to-end tests write it.
        goMod = builtins.toFile "go.mod" "module example.org/e2e/${case.name}\n\ngo 1.23\n";
      }
    );

  check =
    case:
    let
      project = programFor case;
      want = builtins.toFile "want.json" (builtins.toJSON case.want);
    in
    if case.command == "run" then
      lib.concatStringsSep " " [
        "run ${case.name} ${want} env"
        (lib.escapeShellArgs (lib.mapAttrsToList (n: v: "${n}=${v}") (case.env or { })))
        (lib.getExe project.development.program)
        (lib.escapeShellArgs (programArgs case))
        "<${builtins.toFile "stdin" (case.stdin or "")}"
      ]
    else if case.command == "test" then
      "tests ${case.name} ${want} ${
        lib.escapeShellArg (toString (case.flags or [ ]))
      } ${srcOf case} ${toString (builtins.attrValues project.testBinaries)}"
    else
      "";

  # A release build of the tests gives the same, failures, seeds and time limits included.
  releaseTests =
    let
      both = builtins.filter (
        c:
        lib.elem c.name [
          "property_failure"
          "test_failing"
          "test_timeout"
        ]
      ) cases;
    in
    assert builtins.length both == 3;
    lib.concatMapStringsSep "\n" (
      case:
      "tests ${case.name} ${builtins.toFile "want.json" (builtins.toJSON case.want)} ${
        lib.escapeShellArg (toString (case.flags or [ ]))
      } ${srcOf case} ${toString (builtins.attrValues (programFor case).releaseTestBinaries)}"
    ) both;
  # Its tests have the names of what stands beside tests.
  init = programFor (lib.findFirst (c: c.name == "go_init") null cases);

  # Tests that fail in every way that there is, beside others.
  wrongTests =
    (build {
      src = ../tests/nix_tests;
      name = "tests";
      mains = { };
      testTimeout = "3s";
      testSeed = 7;
    }).test;

  # The cases with a Go package in the project.
  ownGo = builtins.filter (c: builtins.pathExists (srcOf c + "/goside")) cases;

  synthetic = mainOf ../tests/nix_modules;
  http = mainOf (examples + "/http");
  goerrors =
    (build {
      src = ../tests/nix_goerrors;
      name = "goerrors";
      mains.main = "Main";
    }).check.results;

  # An edit of a body must leave what importers depend on as it is.
  edits =
    let
      without = text: removeAttrs (interface text) [ "generic" ];
      file = path: builtins.readFile (../tests/nix_modules + "/${path}");
      same =
        path: from: to:
        let
          text = file path;
          edited = builtins.replaceStrings [ from ] [ to ] text;
        in
        assert edited != text;
        assert interface text == interface edited;
        true;
      differs =
        path: from: to:
        !(same' path from to);
      same' =
        path: from: to:
        interface (file path) == interface (builtins.replaceStrings [ from ] [ to ] (file path));
    in
    assert same "Shapes/Area.kelp" "width * height" "height * width";
    assert same "Shapes/Area.kelp" "Int unit = 1" "Int unit = 2 - 1";
    # Importers never compile in a method of an instance for a type without
    # variables.
    assert same "Shapes/Shape.kelp" "{ value._describe() }" "{ value._describe() ++ \"\" }";
    # A generic function is compiled into the modules that use it, and is no part
    # of what the others depend on.
    assert differs "Lists.kelp" "a first" "a other";
    assert differs "Lists.kelp" "[] -> other" "else -> other";
    assert
      without (file "Lists.kelp")
      == without (builtins.replaceStrings [ "[] -> other" ] [ "else -> other" ] (file "Lists.kelp"));
    true;

  # Tests with effects get the project's files, but a module is none of them:
  # with one they would all run again after every edit.
  unmoved =
    let
      filesOf =
        filter:
        let
          src = builtins.path {
            name = "project";
            path = ../tests/nix_modules;
            inherit filter;
          };
        in
        "${(build {
          inherit src;
          name = "files";
          mains = { };
        }).testProject
        }";
      without = name: filesOf (path: _: baseNameOf path != name);
    in
    assert without "" == without "Drafts.kelp";
    assert without "" == without "Area.kelp";
    assert without "" != without "stdout";
    true;

  # How many steps a project takes. Each costs a sandbox and entries in Nix's
  # database, and what it writes, whatever it does: with a step for each test and
  # one for each test binary, a large program had more of those than of modules.
  steps =
    let
      count =
        derivations:
        builtins.length (lib.unique (map (d: builtins.unsafeDiscardStringContext d.drvPath) derivations));
      modules = builtins.attrValues synthetic.modules;
    in
    # Four names, of the tests of two modules.
    assert builtins.length (builtins.attrNames synthetic.checks) == 4;
    assert count (builtins.attrValues synthetic.checks) == 2;
    assert
      count (
        lib.concatMap (m: [
          m.api
          m.impl
        ]) modules
      ) == 2 * builtins.length modules;
    true;
in
assert edits;
assert unmoved;
assert steps;
assert ownGo != [ ];
pkgs.runCommand "per-module"
  {
    nativeBuildInputs = [
      kelp
      pkgs.curl
      pkgs.go
      pkgs.jq
    ];
    __darwinAllowLocalNetworking = true;
    passthru = { inherit synthetic http; };
  }
  ''
    fail() { echo "$1: $2"; exit 1; }
    run() {
      name=$1 want=$2 status=0
      shift 2
      "$@" >stdout 2>stderr || status=$?
      [ "$status" = "$(jq .exit "$want")" ] || { cat stderr; fail "$name" "exit status $status"; }
      # A case that does not say what is printed does not mind.
      for stream in stdout stderr; do
        if jq -e "has(\"$stream\")" "$want" >/dev/null; then
          diff <(jq -j ".$stream" "$want") $stream || fail "$name" "different $stream"
        fi
      done
    }
    tests() {
      name=$1 want=$2 flags=$3 project=$4
      shift 4
      : >results
      for dir; do
        rm -rf ran
        kelp compile-module run-tests --tests "$dir" --out ran --project "$project" --except $flags || true
        cat ran/results.jsonl >>results
      done
      diff <(jq -c '.tests[] | [.module, .test, .pure, .status, .line // null]' "$want" | sort) \
        <(jq -c --slurpfile want "$want" '. as $r
            | ($want[0].tests[] | select(.module == $r.module and .test == $r.test)) as $w
            | [.module, .test, .pure, .status, (if $w.line then .span.start.line else null end)]' results | sort) ||
        fail "$name" "different test results"
    }

    ${lib.concatMapStringsSep "\n" check cases}
    ${releaseTests}

    # The words before a module and the names of tests are never taken for each other.
    for ran in ${init.test.HashesTest} ${init.test.release.HashesTest} ${init.test.results.HashesTest} \
      ${init.test.release.results.HashesTest}; do
      [ "$(jq -r .status "$ran/results.jsonl" | sort | uniq -c | xargs)" = "4 pass" ] || fail go_init "$ran"
    done
    ${lib.concatMapStringsSep "\n"
      (test: ''
        [ "$(jq -r .test ${init.test.HashesTest.${test}}/results.jsonl)" = ${test} ] || fail go_init ${test}
        [ "$(jq -r .test ${
          init.test.release.HashesTest.${test}
        }/results.jsonl)" = ${test} ] || fail go_init ${test}
      '')
      [
        "name"
        "release"
        "results"
      ]
    }
    # The one is made by the go command of the program as a whole, the other linked
    # from the modules.
    go version -m ${init.releaseTestBinaries.HashesTest}/tests | grep -q "trimpath=true" || fail go_init "no release"
    ! go version -m ${init.testBinaries.HashesTest}/tests | grep -q "trimpath=true" || fail go_init "a release"
    # All modules together, and one in which Nix takes another function for a test.
    for ran in ${init.test} ${init.test.release} ${init.test.results} ${init.test.release.results}; do
      [ "$(jq -r .status "$ran/results.jsonl" | sort | uniq -c | xargs)" = "4 pass" ] || fail go_init "$ran"
    done
    for ran in ${init.test.Ask} ${init.test.release.Ask} ${init.test.release.results.Ask}; do
      [ -e "$ran/results.jsonl" ] && [ ! -s "$ran/results.jsonl" ] || fail go_init "$ran"
    done
    # The end of a process and a time limit cost no other module a result, and both
    # builds say the same of everything, in the same order.
    diff ${wrongTests.results}/results.jsonl ${wrongTests.release.results}/results.jsonl || fail nix_tests "the builds differ"
    jq -r '"\(.module).\(.test) \(.status)"' ${wrongTests.release.results}/results.jsonl >said
    diff ${../tests/nix_tests}/results said || fail nix_tests "other results"

    # Nothing is wrong in them, also with the Go packages that http uses
    # and with a project's own.
    cat ${
      lib.concatMapStringsSep " " (c: "${c}/errors.jsonl") (
        [
          synthetic.check
          http.check
          http.check.results
        ]
        ++ map (c: (programFor c).check) ownGo
      )
    } >errors
    [ ! -s errors ] || fail check "errors in right projects"
    # In the wrong ones it finds what the cases expect, and nothing else.
    refused() {
      diff <(jq -c '.diagnostics[] | [.code, .file, .line, .col]' "$2" | sort) \
        <(jq -c '[.code, .span.file, .span.start.line, .span.start.col]' "$3" | sort) ||
        fail "$1" "other errors"
    }
    ${lib.concatMapStringsSep "\n" (
      c:
      "refused ${c.name} ${builtins.toFile "want.json" (builtins.toJSON c.want)} ${(programFor c).check.results}/errors.jsonl"
    ) refused}
    # A Go package that does not compile and one that go.mod does not have are
    # errors among the others.
    found=0
    while read -r want <&3 && read -r got <&4; do
      jq -en --argjson want "$want" --argjson got "$got" \
        '$want[:4] == [$got.code, $got.span.file, $got.span.start.line, $got.span.start.col]
          and ($got.message | startswith($want[4]))' >/dev/null ||
        fail goerrors "$got"
      found=$((found + 1))
    done 3<${../tests/nix_goerrors}/errors.json 4<${goerrors}/errors.jsonl
    [ "$found" = 3 ] && [ "$(wc -l <${goerrors}/errors.jsonl)" -eq 3 ] || fail goerrors "$found errors"
    grep -q "Int doubled(Int n)" ${synthetic.doc}/Lists.txt || fail doc "no Lists.doubled"

    ${lib.getExe synthetic} >stdout
    diff ${../tests/nix_modules/stdout} stdout || fail nix_modules "different output"
    cat ${lib.concatMapStringsSep " " (c: "${c}/results.jsonl") (builtins.attrValues synthetic.checks)}

    PORT=18473 ${lib.getExe http} &
    server=$!
    curl --silent --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:18473/hello | tee reply
    kill "$server"
    grep -q "path: /hello" reply || fail http "unexpected reply"
    # The directory compile-module works in.
    if grep -r -l kelp-module- ${synthetic} ${
      lib.concatMapStringsSep " " (m: "${m.api} ${m.impl}") (builtins.attrValues synthetic.modules)
    }; then
      fail nix_modules "a build path in the output"
    fi
    touch "$out"
  ''
