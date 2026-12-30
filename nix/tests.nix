# The Go tests, one derivation per group of packages. Each has only the files
# its packages are built from, so that an edit repeats the tests it can change
# and no others.
{
  pkgs,
  goModules,
  goCache,
  shipped,
  corpusModules,
  corpusCache,
}:
let
  inherit (pkgs) lib;
  inherit (lib) fileset;
  inherit (builtins)
    attrNames
    concatStringsSep
    elemAt
    filter
    isList
    readDir
    readFile
    split
    ;
  root = ../.;
  dirOf = package: if package == "kelp" then root else root + "/${lib.removePrefix "kelp/" package}";

  # What the Go files of a directory import from this module.
  importsOf =
    package:
    let
      dir = dirOf package;
      files = filter (lib.hasSuffix ".go") (attrNames (readDir dir));
      imports =
        file:
        map (m: elemAt m 1) (
          filter isList (
            split "\n(import )?[\t ]*[a-zA-Z_.]* *\"(kelp(/[a-z/]+)?)\"" (readFile (dir + "/${file}"))
          )
        );
    in
    filter (p: builtins.pathExists (dirOf p)) (
      lib.unique (lib.concatMap (f: map (m: m) (imports f)) files)
    );

  filesOf =
    package:
    if package == "kelp" then
      # embed.go, and what it puts into the compiler.
      fileset.unions [
        ../embed.go
        ../rt
        ../std
        ../lib
      ]
    else
      dirOf package;

  closure =
    packages:
    map (n: n.key) (
      builtins.genericClosure {
        startSet = map (key: { inherit key; }) packages;
        operator = { key }: map (key: { inherit key; }) (importsOf key);
      }
    );

  goTest =
    name:
    {
      # Directories below the root, as "internal/check".
      packages,
      # The packages whose files are needed, when those are fewer.
      builtFrom ? packages,
      # Files that tests read besides those of the packages they import.
      reads ? [ ],
      env ? { },
      script ? ''
        go vet ${targets packages}
        go test ${targets packages}
      '',
    }:
    pkgs.stdenv.mkDerivation (
      {
        name = "kelp-test-${name}";
        src = fileset.toSource {
          inherit root;
          fileset = fileset.unions (
            [
              ../go.mod
              ../go.sum
            ]
            ++ map filesOf (closure (map (p: "kelp/${p}") builtFrom))
            ++ reads
          );
        };
        nativeBuildInputs = [ pkgs.go ];
        CGO_ENABLED = "0";
        buildPhase = ''
          runHook preBuild
          export HOME=$TMPDIR GOPROXY=off GOCACHE=$TMPDIR/go-cache
          ${goCache.use}
          ln -s ${goModules} vendor
          if [ -d internal/goimport ]; then
            cp -f ${shipped} internal/goimport/stdcache/std.zip
          fi
          ${script}
          runHook postBuild
        '';
        installPhase = ''
          touch "$out"
        '';
        dontFixup = true;
      }
      // env
    );
  targets = packages: concatStringsSep " " (map (p: "./${p}") packages);

  ofType = extensions: dir: fileset.fileFilter (file: lib.any file.hasExt extensions) dir;
  cases = fileset.difference (ofType [
    "kelp"
    "json"
    "mod"
    "sum"
    "go"
    "c"
    "facts"
  ] ../tests) ../tests/corpus;
  examples = fileset.unions [
    (ofType [
      "kelp"
      "mod"
      "sum"
      "go"
      "c"
    ] ../examples)
    ../examples/http/vendor
    ../examples/uptime/vendor
  ];
  # One half of test-emit runs these and the other skips them, so none is missed.
  emitCorpus = "^Test(Corpus|OptimizedCorpus|Concurrent|RandomConcurrency)$";
  corpus = {
    packages = [ "tests/corpus" ];
    env = {
      KELP_CORPUS = "required";
      # go-sqlite3 has other declarations without C.
      CGO_ENABLED = "1";
    };
  };
  corpusFiles = ofType [
    "go"
    "mod"
    "sum"
    "kelp"
  ] ../tests/corpus;
  corpusScript = pattern: ''
    ${(import ./gocache.nix { inherit pkgs; }).use [
      goCache.cache
      corpusCache
    ]}
    ln -s ${corpusModules} tests/corpus/modules/vendor
    export KELP_CORPUS_DIR=$NIX_BUILD_TOP/programs
    go test ./tests/corpus -v -timeout 40m -run ${lib.escapeShellArg pattern}
  '';
in
lib.mapAttrs goTest (
  {
    test-base.packages = [
      "internal/core"
      "internal/derive"
      "internal/diag"
      "internal/iface"
      "internal/stdlist"
      "internal/syntax"
      "internal/types"
    ];
    test-gocache.packages = [ "nix/gocache" ];
    # What colours a file, and the fixtures of the highlighters without the
    # compiler: every Kelp file of the repository is read.
    test-highlight = {
      packages = [ "internal/highlight" ];
      reads = [
        (ofType [ "kelp" ] ../.)
        ../doc/highlighting.md
        ../website/test
      ];
    };
    test-goimport = {
      packages = [ "internal/goimport" ];
      env.KELP_SHIPPED = "required";
    };
    test-check.packages = [ "internal/check" ];
    # In two halves, each about as long: by itself it was the longest of all tests,
    # and on macOS not far from the ten minutes that Go gives a package.
    # Concurrent programs run under Go's race detector too, which must work
    # here instead of being skipped.
    test-emit = {
      packages = [ "internal/emit" ];
      env.KELP_REQUIRE_RACE = "1";
      script = ''
        go vet ./internal/emit
        go test ./internal/emit -skip '${emitCorpus}'
      '';
    };
    test-emit-corpus = {
      packages = [ "internal/emit" ];
      env.KELP_REQUIRE_RACE = "1";
      script = "go test ./internal/emit -run '${emitCorpus}'";
    };
    test-driver = {
      packages = [
        "internal/driver"
        "cmd/kelp"
      ];
      reads = [
        cases
        examples
      ];
    };
    # The steps that program.nix plans, against builds from nothing.
    per-module-edits = {
      packages = [ "internal/driver" ];
      reads = [
        ./steps.nix
        ./reduce.nix
        ./sources.nix
        ./synthetic.sh
        cases
        examples
      ];
      env = {
        KELP_NIX_LIB = "${pkgs.path + "/lib"}";
        nativeBuildInputs = [
          pkgs.go
          pkgs.nix
        ];
      };
      script = "go test ./internal/driver -run '^Test(NixSteps|DotSteps)' -timeout 20m -v";
    };
    test-rt = {
      packages = [ "rt" ];
      script = ''
        go vet ./rt
        go test ./rt
        CGO_ENABLED=1 go test -race ./rt
      '';
    };
    e2e = {
      packages = [
        "tests"
        "cmd/kelp"
      ];
      reads = [
        cases
        examples
      ];
      # The case of a Go package that needs C must not be skipped here.
      env.KELP_E2E_CC = "required";
      script = ''
        go vet ./tests
        go test ./tests -timeout 20m -run '^TestEndToEnd$'
      '';
    };
    # What compares whole builds, and all else in tests/ that is no case.
    e2e-more = {
      packages = [
        "tests"
        "cmd/kelp"
      ];
      reads = [
        cases
        examples
        # The library's approved API, which a test compares std/ with.
        ../doc/std-api
        # The skills, which must name what the library has.
        ../skills
        # What holds the wrappers to their promises (promises_test.go).
        ../tests/corpus/programs/crypto
      ];
      # The case of a Go package that needs C must not be skipped here.
      env.KELP_E2E_CC = "required";
      script = "go test ./tests -timeout 20m -skip '^(TestEndToEnd|TestLibrary|TestSkills)$'";
    };
    # The samples of the skills, each compiled.
    skills = {
      packages = [
        "tests"
        "cmd/kelp"
      ];
      reads = [
        cases
        examples
        ../skills
      ];
      env.KELP_E2E_CC = "required";
      script = "go test ./tests -run '^TestSkills$'";
    };
    # Go and C programs that call Kelp, one build after another.
    library = {
      packages = [
        "tests"
        "cmd/kelp"
      ];
      reads = [ cases ];
      env.KELP_E2E_CC = "required";
      script = "go test ./tests -run '^TestLibrary$'";
    };
    # Results and allocations of the benchmark programs; times are for
    # `nix run .#bench`.
    bench-allocations = {
      packages = [ "internal/emit" ];
      reads = [ ../bench ];
      script = "go test ./internal/emit -run TestBenchmarkAllocations";
    };
    case-sources = {
      packages = [ "internal/check" ];
      reads = [
        cases
        examples
      ];
      env.KELP_E2E_CC = "required";
      script = "go test ./internal/check -run TestCaseSources";
    };
  }
  # GitHub's macOS machines have too little memory for the corpus.
  // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
    # What can be imported concerns the importer alone.
    corpus-import = corpus // {
      builtFrom = [ "internal/goimport" ];
      reads = [
        (fileset.difference corpusFiles (
          fileset.unions [
            ../tests/corpus/use_test.go
            ../tests/corpus/programs_test.go
          ]
        ))
      ];
      script = corpusScript "^TestCorpus$";
    };
    corpus-use = corpus // {
      reads = [ corpusFiles ];
      script = ''
        ${corpusScript "^(TestCorpusCompiles|TestPrograms)$"}
      '';
    };
  }
)
