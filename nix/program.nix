# The programs and tests of a Kelp project, built with one derivation per
# module (SPEC.md section 17, doc/decisions-driver.md, "Per-module builds").
# project.nix is the function for users.
{
  pkgs,
  kelp,
  # Whether the project is compiled for Go.erasing. Go's packages then differ
  # from the usual ones, the standard library included.
  erasing ? false,
}:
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

  # As in buildEnv of internal/driver/goprogram.go.
  experiment = lib.optionalAttrs erasing { KELP_GOEXPERIMENT = "runtimesecret"; };
  canErase =
    let
      platform = pkgs.stdenv.hostPlatform;
    in
    platform.isLinux && (platform.isx86_64 || platform.isAarch64);

  # Not mkDerivation: these are most of a program's derivations, and neither
  # they nor their evaluation should pay for a shell environment.
  step = name: args: stepWith name args { };
  stepWith =
    name: args: more:
    derivation (
      experiment
      // more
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

  # Made with Go alone, so that it outlives a change of the compiler.
  goStd = import ./go-std.nix { inherit pkgs; };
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
  scan = scanAs null;
  scanAs =
    package: files:
    lib.mapAttrs (
      name: file:
      let
        text = readFile file;
        found = reduce text;
        sides =
          imports:
          let
            of = kind: lib.unique (map (i: i.path) (filter (i: i.kind == kind) imports));
          in
          {
            deps = lib.unique (lib.optional (name != prelude) prelude ++ of "kelp");
            go = of "go";
          };
      in
      found
      // sides found.imports
      // {
        inherit text package;
        # The same for what importers depend on. known has all modules.
        interfaceIn =
          known:
          let
            i = found.interface (variantsIn known);
          in
          { inherit (i) reduced; } // sides i.imports;
      }
    ) files;

  # The variants of the types that a module declares or re-exports.
  variantsIn =
    known: module:
    if hasAttr module known then
      known.${module}.variants ++ lib.concatMap (variantsIn known) known.${module}.exports
    else
      [ ];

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

  shipped = name: lib.hasPrefix "Std." name || lib.hasPrefix "Lib." name;

  # Fails for a module that is missing or imports itself, however indirectly.
  checked =
    sources: roots:
    let
      known = std.modules // sources;
      closure = genericClosure {
        startSet = map (key: { inherit key; }) roots;
        operator =
          { key }:
          map (
            dep:
            if
              hasAttr dep known && known.${key}.package != null && known.${dep}.package == null && !shipped dep
            then
              throw "kelp: ${fileOf key} of the package ${known.${key}.package} imports ${dep} of the project; a package sees its own modules and those of other packages"
            else if hasAttr dep known then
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

  modulePath =
    goMod:
    let
      found = lib.findFirst (l: l != null) null (
        map (l: match "module[ \t]+\"?([^\" \t]+).*" l) (lib.splitString "\n" (readFile goMod))
      );
    in
    if found == null then throw "kelp: ${toString goMod} declares no module path" else head found;

  projectModules = dir: lib.filterAttrs (name: _: !shipped name) (modulesIn dir);

  # Generated files are no part of a project.
  cleaned =
    name: path:
    builtins.path {
      inherit name path;
      filter = path: _: baseNameOf path != "_kelp" && baseNameOf path != ".git";
    };

  # A Kelp package: its name is the module path of its go.mod.
  packageOf = src: rec {
    name = modulePath (src + "/go.mod");
    dir = cleaned "kelp-package" src;
    goMod = toFile "go.mod" (readFile (src + "/go.mod"));
    modules = scanAs name (projectModules src);
  };
in
{
  # The directory with go.mod and the Kelp modules.
  src,
  # The entry modules, by the name of the program.
  mains,
  # What to call derivations that belong to no program.
  name,
  # The directories of the Kelp packages the project uses, and of those they
  # use.
  packages ? [ ],
  cgoInputs ? [ ],
  testTimeout ? null,
  testFiles ? { },
  goMod ? src + "/go.mod",
}@project:
let
  modules = scan (projectModules src);
  used = map packageOf packages;

  # Module names are shared by a program and its packages.
  sources =
    let
      add =
        all: more:
        let
          twice = head (attrNames (builtins.intersectAttrs all.modules more.modules));
          of = m: if m.package == null then "the project" else "the package ${m.package}";
        in
        if builtins.intersectAttrs all.modules more.modules != { } then
          throw "kelp: module ${twice} is both in ${of all.modules.${twice}} and in ${of more.modules.${twice}}; rename one of the two"
        else
          { modules = all.modules // more.modules; };
    in
    wrappers // (lib.foldl' add { inherit modules; } used).modules;
  own = filter (module: !hasAttr module std.modules);

  modPath = modulePath goMod;
  goModFile = toFile "go.mod" (readFile goMod);
  ownGo = path: path == modPath || lib.hasPrefix "${modPath}/" path;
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
        if !lib.any (path: foreignGo path && !ownGo path) paths then
          null
        else if hash != null then
          goModules
        else if builtins.pathExists (src + "/vendor") then
          builtins.path {
            name = "kelp-go-vendor";
            path = src + "/vendor";
          }
        else
          throw "kelp: the project uses Go modules, and Nix needs their hash to fetch them. Run \"nix run .#deps\", which writes it to ${hashFile}";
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
  hashFile = "vendor.hash";
  hash =
    if builtins.pathExists (src + "/${hashFile}") then
      lib.trim (readFile (src + "/${hashFile}"))
    else
      null;
  # Named by go.mod, go.sum and the imports, so that a hash left from before a
  # change of theirs is an error and not the modules from before.
  goModules =
    let
      files = builtins.path {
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
      version = builtins.substring 0 12 (
        builtins.hashString "sha256" (
          lib.concatMapStrings (f: if builtins.pathExists f then readFile f else "") [
            (src + "/go.mod")
            (src + "/go.sum")
          ]
          + importsFile
        )
      );
    in
    pkgs.runCommand "${name}-go-modules-${version}"
      {
        nativeBuildInputs = [
          pkgs.go
          pkgs.git
          pkgs.cacert
        ];
        impureEnvVars = lib.fetchers.proxyImpureEnvVars ++ [ "GOPROXY" ];
        outputHashMode = "recursive";
        outputHash = hash;
      }
      ''
        export HOME=$TMPDIR GOTOOLCHAIN=local GOFLAGS=
        cp -R ${files} project
        chmod -R u+w project
        cd project
        ${shellOverlay}
        go mod vendor -overlay "$overlay" -o "$out"
      '';

  # Go's own tools do not read Kelp, and leave out what only Kelp code
  # imports. They are told with a Go file that is not in the project: -overlay
  # makes the go command see it, in a directory that is not there either.
  importsFile = toFile "imports.go" (
    "package imports\n"
    + lib.concatMapStrings (path: "import _ \"${path}\"\n") (
      filter (path: foreignGo path && !ownGo path) goPaths
    )
  );
  shellOverlay = ''
    overlay=$(mktemp)
    printf '{"Replace":{"%s/kelp-imports/imports.go":"%s"}}' "$PWD" ${importsFile} >"$overlay"
  '';

  # Only a program with Go packages from outside the standard library may need
  # a C compiler.
  withC =
    name: args: more:
    pkgs.runCommandCC name
      (
        experiment
        // more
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

  # The checker looks at the Go packages of a program together, so they are
  # one derivation: for the whole project, so that its programs and tests share
  # the modules that import Go packages. The others do not depend on it.
  goPaths = lib.naturalSort (lib.unique (lib.concatMap (m: m.go) reached));
  # The modules of the project and all they import.
  reached =
    let
      known = std.modules // sources;
    in
    map (n: known.${n.key} // { module = n.key; }) (genericClosure {
      startSet = map (key: { inherit key; }) (attrNames modules);
      operator = { key }: map (key: { inherit key; }) (filter (d: hasAttr d known) known.${key}.deps);
    });
  # Only shipped modules can use Go.erasing, always by a qualified name.
  erases = lib.any (
    m: shipped m.module && m.module != "Std.Go" && lib.hasInfix ".erasing" m.text
  ) reached;
  foreign = lib.any foreignGo goPaths;
  goProject = goProjectFor goPaths;
  goPackages = (if foreign then withC else stepWith) "kelp-go-packages" (
    [
      "go-packages"
      "--std"
      "${goStd}"
      "--project"
      "${goProject}"
    ]
    ++ flags "--package-mod" (map (p: p.goMod) used)
    ++ [ "--" ]
    ++ goPaths
  ) { };

  # One program or test binary: roots and all they import.
  programOf =
    roots:
    let
      linked = checked sources roots;
      names = own linked;
      usesGo = lib.any (m: sources.${m}.go != [ ]) names;
      known = std.modules // sources;
      # What the interface of a module is made from: less than its imports, so
      # that a change below it stops at the modules that show it to others. The
      # wrapper libraries are compiled as they are.
      interfaces = lib.genAttrs names (
        m: if hasAttr m wrappers then sources.${m} else sources.${m}.interfaceIn known
      );
      # As seesGo of internal/driver/graph.go: the step may meet a Go value.
      sees = side: side.go != [ ] || lib.any (d: interfaceSees.${d} or false) side.deps;
      interfaceSees = lib.mapAttrs (_: sees) interfaces;
      goSide = [
        "--go-packages"
        "${goPackages}"
        "--project"
        "${goProject}"
      ];
      apis =
        std.apis
        // lib.genAttrs names (
          module:
          let
            m = sources.${module};
            i = interfaces.${module};
          in
          api {
            inherit module;
            deps = map (d: apis.${d}) i.deps;
            env = lib.optionalAttrs (!hasAttr module wrappers) (withSource i.reduced);
            more =
              lib.optionals (m.package != null) [
                "--package"
                m.package
              ]
              ++ lib.optionals interfaceSees.${module} goSide;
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
          ++ flags "--dep" (map (d: apis.${d}) sources.${module}.deps)
          ++ lib.optionals (sees sources.${module}) goSide
          ++ lib.optional (elem module (lib.attrValues mains)) "--entry"
        ) (withSource sources.${module}.text)
      );
    in
    {
      inherit names apis impls;
      link =
        kind: name: more:
        (if foreign && usesGo then withC else stepWith) name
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
            ++ lib.optionals usesGo [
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

  testFilesDir = pkgs.linkFarm "kelp-test-files" testFiles;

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
      value = stepWith "kelp-test-${module}-other" (
        [
          "run-tests"
          "--tests"
          "${binary}"
          "--project"
          "${cleaned "kelp-project" src}"
          "--except"
        ]
        ++ timeout
        ++ [ "--" ]
        ++ pure
      ) (lib.optionalAttrs (testFiles != { }) { KELP_TEST_FILES = "${testFilesDir}"; });
    };

  checks = listToAttrs (lib.concatMap testsOf testModules);

  development =
    name: main:
    let
      program = programOf [ main ];
    in
    program.link "link" name [
      "--main"
      main
    ]
    // {
      # Each module's derivations.
      modules = lib.mapAttrs (m: impl: {
        inherit impl;
        api = program.apis.${m};
      }) program.impls;
    };

  # A release build is one derivation: it compiles the program as a whole.
  release =
    name: main:
    pkgs.stdenv.mkDerivation {
      inherit name;
      src = cleaned "kelp-project" src;
      nativeBuildInputs = [
        kelp
        pkgs.go
        pkgs.pkg-config
      ];
      buildInputs = cgoInputs;
      KELP_PACKAGES = packagePath;
      buildPhase = ''
        runHook preBuild
        export HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache GOPROXY=off
        ${lib.optionalString (hash != null) "ln -s ${goModules} vendor"}
        kelp build --release -o "$out/bin/${name}" ${fileOf main}
        runHook postBuild
      '';
      dontInstall = true;
    };

  packagePath = concatStringsSep ":" (map (p: "${p.dir}") used);

  programs =
    build:
    lib.mapAttrs (
      name: main:
      if !hasAttr main modules then
        throw "kelp: there is no file ${fileOf main} for the entry module ${main}"
      else
        build name main // { meta.mainProgram = name; }
    ) mains;
in
if erases && canErase && !erasing then
  import ./program.nix {
    inherit pkgs kelp;
    erasing = true;
  } project
else
  {
    development = programs development;
    release = programs release;
    # The tests of every module of the project, as checks for a flake.
    inherit checks;
    # The binary that runs a module's tests.
    testBinaries = lib.genAttrs testModules testBinary;
    # Every module of the project, also those no program uses.
    types = pkgs.writeText "${name}-types" (
      concatStringsSep "\n" (
        lib.mapAttrsToList (_: impl: "${impl}") (programOf (attrNames modules)).impls
      )
    );
    # What nix/deps.nix completes go.mod with: the imports, and the files whose
    # requirements the wrapper libraries and packages state.
    deps = {
      inherit shellOverlay;
      requirements =
        map (p: p.goMod) used
        ++ lib.concatMap (
          m:
          let
            file = ../lib + "/${lib.replaceStrings [ "." ] [ "/" ] m.module}.go.mod";
          in
          lib.optional (lib.hasPrefix "Lib." m.module && builtins.pathExists file) file
        ) reached;
    };
    # What the project's shell tells kelp and the tests.
    shellVariables =
      lib.optionalAttrs (used != [ ]) { KELP_PACKAGES = packagePath; }
      // lib.optionalAttrs (testFiles != { }) { KELP_TEST_FILES = "${testFilesDir}"; };
  }
