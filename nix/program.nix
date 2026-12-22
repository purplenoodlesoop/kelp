# kelp.lib.<system>.buildProgram: a Kelp program built with one derivation per
# module (SPEC.md section 17, doc/decisions-driver.md, "Per-module builds").
{ pkgs, kelp }:
let
  inherit (pkgs) lib;
  inherit (builtins)
    attrNames
    concatStringsSep
    elem
    filter
    genericClosure
    hasAttr
    head
    length
    listToAttrs
    map
    match
    readDir
    readFile
    toFile
    ;
  reduce = import ./reduce.nix { inherit lib; };

  # Not mkDerivation: these are most of a program's derivations, and neither
  # they nor their evaluation should pay for a shell environment.
  step = name: args: stepWith name args { };
  stepWith =
    name: args: more:
    derivation (
      more
      // {
        inherit name;
        inherit (pkgs.stdenv.hostPlatform) system;
        builder = lib.getExe kelp;
        args = [
          "compile-module"
          (head args)
          "--out"
          (placeholder "out")
        ]
        ++ lib.tail args;
        PATH = "${pkgs.go}/bin";
      }
    );

  fileOf = module: lib.replaceStrings [ "." ] [ "/" ] module + ".kelp";
  flags =
    flag:
    lib.concatMap (value: [
      flag
      "${value}"
    ]);

  goStd = step "kelp-go-std" [ "go-std" ];
  runtime = step "kelp-runtime" [
    "runtime"
    "--std"
    "${goStd}"
  ];

  # The modules below dir, by name, as kelp finds them.
  modulesIn =
    let
      walk =
        prefix: dir:
        let
          entries = readDir dir;
          below = lib.concatMap (
            name:
            if entries.${name} == "directory" then
              if match "[A-Z][A-Za-z0-9_]*" name == null || (readDir (dir + "/${name}")) ? "go.mod" then
                [ ]
              else
                walk "${prefix}${name}." (dir + "/${name}")
            else
              let
                module = match "([A-Z][A-Za-z0-9_]*)[.]kelp" name;
              in
              if module == null then
                [ ]
              else
                [
                  {
                    name = prefix + head module;
                    value = dir + "/${name}";
                  }
                ]
          ) (attrNames entries);
        in
        below;
    in
    dir: listToAttrs (walk "" dir);

  prelude = "Std.Prelude";

  # What each module imports, with the prelude, which no module writes.
  scan =
    files:
    lib.mapAttrs (
      name: file:
      let
        text = readFile file;
        found = reduce text;
        of = kind: lib.unique (map (i: i.path) (filter (i: i.kind == kind) found.imports));
      in
      found
      // {
        inherit text;
        deps = lib.unique (lib.optional (name != prelude) prelude ++ of "kelp");
        go = of "go";
      }
    ) files;

  # A module's archive is an output of its own, which refers to nothing else.
  # The link step has every archive as an input, and Nix goes through all that
  # each input refers to: with 2,000 modules, that took it over a minute.
  archive = {
    outputs = [
      "out"
      "archive"
    ];
  };

  # In the derivation, not a file of its own in the store: Nix writes those one
  # by one, which is most of the time of a first evaluation.
  withSource = source: {
    inherit source;
    passAsFile = [ "source" ];
  };

  api =
    {
      module,
      deps,
      more ? [ ],
      env ? { },
    }:
    stepWith "kelp-${module}" (
      [
        "api"
        "--archive"
        (placeholder "archive")
        "--runtime"
        "${runtime}"
        "--module"
        module
      ]
      ++ flags "--dep" deps
      ++ more
    ) (archive // env);

  # The standard library's modules, shared by every program.
  std =
    let
      files = lib.filterAttrs (name: _: lib.hasPrefix "Std." name) (modulesIn ../std);
      modules = scan files;
    in
    {
      inherit modules;
      apis = lib.mapAttrs (
        module: m:
        api {
          inherit module;
          deps = map (d: std.apis.${d}) m.deps;
        }
      ) modules;
    };

  # The wrapper libraries import Go packages of the program's go.mod, so
  # each program compiles those it uses.
  wrappers = scan (lib.filterAttrs (name: _: lib.hasPrefix "Lib." name) (modulesIn ../lib));

  # Fails for a module that is missing or imports itself, however indirectly.
  checked =
    modules: roots:
    let
      known = std.modules // wrappers // modules;
      closure = genericClosure {
        startSet = map (key: { inherit key; }) roots;
        operator =
          { key }:
          map (
            dep:
            if hasAttr dep known then
              { key = dep; }
            else
              throw "kelp: ${fileOf key} imports ${dep}, but there is no file ${fileOf dep} in ${
                if lib.hasPrefix "Std." dep then
                  "the standard library"
                else if lib.hasPrefix "Lib." dep then
                  "the wrapper libraries"
                else
                  "the project"
              }"
          ) known.${key}.deps;
      };
      names = map (n: n.key) closure;
      # Takes away the modules whose imports are all taken away, until none is
      # left or the rest is a cycle and what depends on it.
      peel =
        done: left:
        let
          ready = lib.partition (n: lib.all (d: hasAttr d done) known.${n}.deps) left;
        in
        if left == [ ] then
          names
        else if ready.right == [ ] then
          throw "kelp: import cycle: ${concatStringsSep " -> " (cycle done [ (head left) ])}"
        else
          peel (done // lib.genAttrs ready.right (_: true)) ready.wrong;
      cycle =
        done: path:
        let
          next = lib.findFirst (d: !hasAttr d done) null known.${lib.last path}.deps;
          from = lib.lists.findFirstIndex (m: m == next) null path;
        in
        if from == null then cycle done (path ++ [ next ]) else lib.drop from path ++ [ next ];
    in
    peel { } names;

in
{
  # The directory with go.mod and the Kelp modules.
  src,
  # The entry module, "Main" or "Tools.Report"; null for a project that has
  # only tests.
  main ? "Main",
  name ? if main == null then "tests" else lib.toLower (lib.last (lib.splitString "." main)),
  # The hash of the project's Go dependencies; null when it has none or
  # carries them in vendor/.
  vendorHash ? null,
  # The C libraries that Go packages of the program use through cgo. Kelp finds
  # out by itself whether cgo is needed.
  cgoInputs ? [ ],
  # A release build is one derivation: it compiles the program as a whole.
  release ? false,
  # The longest a test may take, "90s"; null for the default of kelp test.
  testTimeout ? null,
  # Another go.mod than the one in src.
  goMod ? src + "/go.mod",
}:
let
  modules = scan (
    lib.filterAttrs (name: _: !lib.hasPrefix "Std." name && !lib.hasPrefix "Lib." name) (modulesIn src)
  );
  sources = wrappers // modules;
  own = filter (module: !hasAttr module std.modules);

  modPath = lib.findFirst (l: l != null) null (
    map (l: match "module[ \t]+\"?([^\" \t]+).*" l) (lib.splitString "\n" (readFile goMod))
  );
  goModFile = toFile "go.mod" (readFile goMod);
  ownGo = path: modPath != null && (path == head modPath || lib.hasPrefix "${head modPath}/" path);
  # As the go command tells the standard library from the rest.
  foreignGo = path: ownGo path || lib.hasInfix "." (head (lib.splitString "/" path));

  # What the go command needs of the project. A filter by path is of no use
  # here: src may be reached through a symbolic link, which it does not say.
  goProjectFor =
    paths:
    let
      own = name: lib.optional (builtins.pathExists (src + "/${name}")) name;
      copied = name: {
        inherit name;
        path = toFile name (readFile (src + "/${name}"));
      };
      vendor =
        if !lib.any foreignGo paths then
          null
        else if vendorHash != null then
          goModules
        else if builtins.pathExists (src + "/vendor") then
          builtins.path {
            name = "kelp-go-vendor";
            path = src + "/vendor";
          }
        else
          null;
      goFiles = builtins.path {
        name = "kelp-go-sources";
        path = src;
        filter =
          path: _:
          let
            base = baseNameOf path;
          in
          base != "vendor"
          && !lib.hasSuffix ".kelp" base
          && !lib.hasPrefix "." base
          && !lib.hasPrefix "_" base;
      };
      links = [
        {
          name = "go.mod";
          path = goModFile;
        }
      ]
      ++ map copied (own "go.sum" ++ own "kelp.facts")
      ++ lib.optional (vendor != null) {
        name = "vendor";
        path = vendor;
      };
    in
    pkgs.runCommandLocal "kelp-go-project" { } ''
      ${
        if lib.any ownGo paths then "cp -R ${goFiles} \"$out\"; chmod -R u+w \"$out\"" else "mkdir \"$out\""
      }
      ${concatStringsSep "\n" (map (l: "ln -sfn ${l.path} \"$out/${l.name}\"") links)}
    '';
  goModules =
    (pkgs.buildGoModule {
      pname = "${name}-go";
      version = "0";
      src = builtins.path {
        name = "kelp-go-files";
        path = src;
        filter =
          path: type:
          type == "directory"
          || lib.any (s: lib.hasSuffix s path) [
            ".go"
            "/go.mod"
            "/go.sum"
          ];
      };
      inherit vendorHash;
    }).goModules;

  # Only a program with Go packages from outside the standard library may need
  # a C compiler.
  withC =
    name: args: more:
    pkgs.runCommandCC name
      (
        more
        // {
          nativeBuildInputs = [
            kelp
            pkgs.go
            pkgs.pkg-config
          ];
          buildInputs = cgoInputs;
        }
      )
      ''
        kelp compile-module ${head args} --out "$out" ${lib.escapeShellArgs (lib.tail args)}
      '';

  # One program or test binary: roots and all they import. The checker looks
  # at the Go packages of a program together, so they are one derivation, and
  # modules that import none do not depend on it.
  programOf =
    roots:
    let
      linked = checked modules roots;
      names = own linked;
      goPaths = lib.naturalSort (lib.unique (lib.concatMap (m: sources.${m}.go) names));
      foreign = lib.any foreignGo goPaths;
      goProject = goProjectFor goPaths;
      goPackages = (if foreign then withC else stepWith) "kelp-go-packages" (
        [
          "go-packages"
          "--std"
          "${goStd}"
          "--project"
          "${goProject}"
          "--"
        ]
        ++ goPaths
      ) { };
      apis =
        std.apis
        // lib.genAttrs names (
          module:
          let
            m = sources.${module};
          in
          api {
            inherit module;
            deps = map (d: apis.${d}) m.deps;
            env = lib.optionalAttrs (!hasAttr module wrappers) (withSource m.reduced);
            more = lib.optionals (m.go != [ ]) [
              "--go-packages"
              "${goPackages}"
              "--project"
              "${goProject}"
            ];
          }
        );
      impls = lib.genAttrs (filter (m: !hasAttr m wrappers) names) (
        module:
        stepWith "kelp-${module}-impl" (
          [
            "impl"
            "--api"
            "${apis.${module}}"
          ]
          ++ lib.optional (module == main && elem main roots) "--entry"
        ) (withSource modules.${module}.text)
      );
    in
    {
      inherit names apis impls;
      link =
        kind: name: more:
        (if foreign then withC else stepWith) name
          (
            [
              kind
              "--name"
              name
              "--runtime"
              "${runtime}"
              "--go-mod"
              goModFile
            ]
            ++ lib.optionals (goPaths != [ ]) [
              "--go-packages"
              "${goPackages}"
            ]
            ++ more
          )
          {
            # Too long for a command line in a large program.
            modules = concatStringsSep "\n" (
              map (m: "api ${m} ${apis.${m}.archive}") linked
              ++ lib.mapAttrsToList (m: impl: "impl ${m} ${impl}") impls
            );
            passAsFile = [ "modules" ];
          };
    };

  program = programOf [ main ];

  testModules = filter (m: modules.${m}.mayTest || modules.${m}.pureTests != [ ]) (attrNames modules);

  timeout = lib.optionals (testTimeout != null) [
    "--timeout"
    testTimeout
  ];

  testBinary =
    module:
    (programOf [ module ]).link "link-tests" "tests" (
      [
        "--main"
        module
      ]
      ++ flags "--expect" modules.${module}.pureTests
    );

  # A check for each pure test, and one for the other tests of a module, which
  # run in a copy of the project, as kelp test runs them in the project.
  testsOf =
    module:
    let
      pure = modules.${module}.pureTests;
      binary = testBinary module;
    in
    map (test: {
      name = "${module}.${test}";
      value = step "kelp-test-${module}.${test}" (
        [
          "run-tests"
          "--tests"
          "${binary}"
        ]
        ++ timeout
        ++ [
          "--"
          test
        ]
      );
    }) pure
    ++ lib.optional modules.${module}.mayTest {
      name = "${module}-other";
      value = step "kelp-test-${module}-other" (
        [
          "run-tests"
          "--tests"
          "${binary}"
          "--project"
          "${builtins.path {
            name = "kelp-project";
            path = src;
            filter = path: _: baseNameOf path != "_kelp" && baseNameOf path != ".git";
          }}"
          "--except"
        ]
        ++ timeout
        ++ [ "--" ]
        ++ pure
      );
    };

  checks = listToAttrs (lib.concatMap testsOf testModules);

  development = program.link "link" name [
    "--main"
    main
  ];

  whole = pkgs.stdenv.mkDerivation {
    inherit name src;
    nativeBuildInputs = [
      kelp
      pkgs.go
      pkgs.pkg-config
    ];
    buildInputs = cgoInputs;
    buildPhase = ''
      runHook preBuild
      export HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache GOPROXY=off
      ${lib.optionalString (vendorHash != null) "ln -s ${goModules} vendor"}
      kelp build --release -o "$out/bin/${name}" ${fileOf main}
      runHook postBuild
    '';
    dontInstall = true;
  };
  tests = {
    # The tests of every module of the project, as checks for a flake.
    inherit checks;
    # The binary that runs a module's tests.
    testBinaries = lib.genAttrs testModules testBinary;
  };
in
if main == null then
  tests
else if !hasAttr main modules then
  throw "kelp: there is no file ${fileOf main} for the entry module ${main}"
else
  (if release then whole else development)
  // tests
  // {
    meta.mainProgram = name;
    # Each module's derivations.
    modules = lib.mapAttrs (m: impl: {
      inherit impl;
      api = program.apis.${m};
    }) program.impls;
  }
