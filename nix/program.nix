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
    listToAttrs
    map
    match
    readDir
    readFile
    toFile
    ;

  # As in buildEnv of internal/driver/goprogram.go.
  experiment = lib.optionalAttrs erasing { KELP_GOEXPERIMENT = "runtimesecret"; };
  erasesOn = platform: platform.isLinux && (platform.isx86_64 || platform.isAarch64);
  canErase = erasesOn pkgs.stdenv.hostPlatform;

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

  flags =
    flag:
    lib.concatMap (value: [
      flag
      "${value}"
    ]);

  # Made with Go alone, so that it outlives a change of the compiler.
  goStd = import ./go-std.nix { inherit pkgs erasing; };
  goStdCache = import ./go-std-cache.nix { inherit pkgs erasing; };
  goCaches = import ./gocache.nix { inherit pkgs; };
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

  inherit (import ./steps.nix { inherit lib; })
    ahead
    fileOf
    shipped
    scan
    checked
    plan
    ;

  # Nix asks every binary cache for each step that it does not have, which takes
  # longer than most of a project's steps, and after an edit no cache has them.
  # Those that are the same in every project it still asks for.
  ownStep.allowSubstitutes = false;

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
      # What the plan says of it.
      given,
      apis,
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
      ++ flags "--dep" (map (d: apis.${d}) given.deps)
      ++ lib.optional given.foreign "--foreign"
      ++ more
    ) (archive // env);

  # The standard library's modules, shared by every program.
  std =
    let
      files = lib.filterAttrs (name: _: lib.hasPrefix "Std." name) (modulesIn ../std);
      modules = scan null files;
      steps = plan {
        known = modules;
        whole = _: true;
      };
    in
    {
      inherit modules;
      apis = lib.mapAttrs (
        module: given:
        api {
          inherit module given;
          inherit (std) apis;
        }
      ) steps.interface;
    };

  # The wrapper libraries import Go packages of the program's go.mod, so
  # each program compiles those it uses.
  wrappers = scan null (lib.filterAttrs (name: _: lib.hasPrefix "Lib." name) (modulesIn ../lib));

  modulePath =
    goMod:
    let
      found = lib.findFirst (l: l != null) null (
        map (l: match "module[ \t]+\"?([^\" \t]+).*" l) (lib.splitString "\n" (readFile goMod))
      );
    in
    if found == null then throw "kelp: ${toString goMod} declares no module path" else head found;

  projectModules = dir: lib.filterAttrs (name: _: !shipped name) (modulesIn dir);

  cleaned =
    name: path:
    builtins.path {
      inherit name path;
      filter = path: _: baseNameOf path != ".git";
    };

  # A Kelp package: its name is the module path of its go.mod.
  packageOf = src: rec {
    name = modulePath (src + "/go.mod");
    dir = cleaned "kelp-package" src;
    goMod = toFile "go.mod" (readFile (src + "/go.mod"));
    modules = scan name (projectModules src);
  };
in
{
  # The directory with go.mod and the Kelp modules.
  src,
  # The entry modules, by the name of the program.
  mains,
  # The libraries that Go calls, by name: { module; path ? null; c ? null; }.
  libraries ? { },
  # What to call derivations that belong to no program.
  name,
  # The directories of the Kelp packages the project uses, and of those they
  # use.
  packages ? [ ],
  cgoInputs ? [ ],
  testTimeout ? null,
  testSeed ? 0,
  testFiles ? { },
  goMod ? src + "/go.mod",
}@project:
let
  modules = scan null (projectModules src);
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
  steps = plan {
    known = std.modules // sources;
    # The wrapper libraries are compiled as they are.
    whole = shipped;
  };

  modPath = modulePath goMod;
  goModFile = toFile "go.mod" (readFile goMod);
  godebug = step "kelp-godebug" [
    "godebug"
    "--go-mod"
    goModFile
  ];
  ownGo = path: path == modPath || lib.hasPrefix "${modPath}/" path;
  # As the go command tells the standard library from the rest.
  foreignGo = path: ownGo path || lib.hasInfix "." (head (lib.splitString "/" path));

  # Whether a package is one of a Go module that go.mod may name. Without that
  # there is nothing to fetch, and the go command says what is wrong with the
  # import. Every word of go.mod counts as the name of a module.
  fetched =
    let
      words = filter (w: lib.isString w && lib.hasInfix "." w) (
        builtins.split "[][ \t\r\n\"(),]+" (readFile goMod)
      );
    in
    path: foreignGo path && !ownGo path && lib.any (m: path == m || lib.hasPrefix "${m}/" path) words;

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
        if !lib.any fetched paths then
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
          + fetchedImports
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
        ${overlayWith fetchedImports}
        go mod vendor -overlay "$overlay" -o "$out"
      '';

  # Go's own tools do not read Kelp, and leave out what only Kelp code
  # imports. They are told with a Go file that is not in the project: -overlay
  # makes the go command see it, in a directory that is not there either.
  importsFile =
    paths:
    toFile "imports.go" (
      "package imports\n" + lib.concatMapStrings (path: "import _ \"${path}\"\n") paths
    );
  fetchedImports = importsFile (filter fetched goPaths);
  overlayWith = imports: ''
    overlay=$(mktemp)
    printf '{"Replace":{"%s/kelp-imports/imports.go":"%s"}}' "$PWD" ${imports} >"$overlay"
  '';
  # What completes go.mod has to know the others too.
  shellOverlay = overlayWith (importsFile (filter (path: foreignGo path && !ownGo path) goPaths));

  # Only a program with Go packages from outside the standard library may need
  # a C compiler. This step finds out, and the links take it from there.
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
    m:
    shipped m.module
    && m.module != "Std.Go"
    && builtins.replaceStrings [ ".erasing" ] [ "" ] m.text != m.text
  ) reached;
  foreign = lib.any foreignGo goPaths;
  goProject = goProjectFor goPaths;
  foundGoPackages = (if foreign then withC else stepWith) "kelp-go-packages" (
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
  # Where something is wrong with them, the check alone gets them, and says it
  # with all else. For the other steps this one fails.
  goPackages = step "kelp-go-checked" [
    "go-checked"
    "--go-packages"
    "${foundGoPackages}"
    "--project"
    "${goProject}"
  ];

  goSide =
    if goPaths == [ ] then
      [ "--no-go-packages" ]
    else
      [
        "--go-packages"
        "${goPackages}"
        "--project"
        "${goProject}"
      ];

  genericFlags = given: flags "--generic" (map (m: generics.${m}) given.generics or [ ]);

  # The steps of every module, which the programs and tests share.
  apis =
    std.apis
    // lib.mapAttrs (
      module: m:
      let
        given = steps.interface.${module};
      in
      api {
        inherit module given apis;
        env = ownStep // lib.optionalAttrs (given ? reduced) (withSource given.reduced);
        more =
          lib.optionals (m.package != null) [
            "--package"
            m.package
          ]
          ++ flags "--without" (given.without or [ ])
          ++ genericFlags given
          ++ lib.optionals given.seesGo goSide;
      }
    ) sources;
  generics = lib.mapAttrs (
    module: given:
    stepWith "kelp-${module}-generic" (
      [
        "generic"
        "--archive"
        (placeholder "archive")
        "--api"
        "${apis.${module}}"
      ]
      ++ flags "--dep" (map (d: apis.${d}) given.deps)
      ++ genericFlags given
      ++ lib.optionals given.seesGo goSide
    ) (archive // ownStep // withSource given.reduced)
  ) steps.generic;
  # What the modules above each take of its code.
  published = lib.mapAttrs (
    module: given:
    stepWith "kelp-${module}-published" (
      [
        "publish"
        "--api"
        "${apis.${module}}"
      ]
      ++ flags "--dep" (map (d: apis.${d}) given.deps)
      ++ lib.optionals given.seesGo goSide
    ) (ownStep // withSource given.reduced)
  ) steps.published;
  impls = lib.mapAttrs (
    module: m:
    let
      given = steps.implementation.${module};
    in
    stepWith "kelp-${module}-impl" (
      [
        "impl"
        "--api"
        "${apis.${module}}"
      ]
      ++ lib.optionals (hasAttr module generics) [
        "--own-generic"
        "${generics.${module}}"
      ]
      ++ flags "--dep" (map (d: apis.${d}) given.deps)
      ++ genericFlags given
      ++ flags "--published" (map (m: published.${m}) given.published)
      ++ lib.optionals given.seesGo goSide
      ++ lib.optional (elem module (lib.attrValues mains)) "--entry"
    ) (ownStep // withSource m.text)
  ) (removeAttrs sources (attrNames wrappers));

  # One program or test binary: roots and all they import.
  programOf =
    roots:
    let
      linked = checked (std.modules // sources) roots;
      names = own linked;
      usesGo = lib.any (m: sources.${m}.go != [ ]) names;
      # Each module's derivations.
      modules = lib.genAttrs (filter (m: hasAttr m impls) names) (m: {
        api = apis.${m};
        impl = impls.${m};
      });
    in
    ahead
      (map (module: [
        steps.interface.${module}
        steps.implementation.${module}
        (steps.generic.${module} or null)
        (steps.published.${module} or null)
      ]) names)
      {
        inherit modules;
        link =
          kind: name: more: env:
          stepWith name
            (
              [
                kind
                "--name"
                name
                "--runtime"
                "${runtime}"
                "--godebug"
                "${godebug}"
              ]
              ++ lib.optionals usesGo [
                "--go-packages"
                "${goPackages}"
              ]
              ++ more
            )
            (
              ownStep
              // {
                # Too long for a command line in a large program.
                modules = concatStringsSep "\n" (
                  map (m: "api ${m} ${apis.${m}.archive}") linked
                  ++ map (m: "generic ${m} ${generics.${m}.archive}") (filter (m: hasAttr m generics) names)
                  ++ lib.mapAttrsToList (m: d: "impl ${m} ${d.impl}") modules
                );
                passAsFile = [ "modules" ];
              }
              // env
            );
      };

  testsIn = module: modules.${module}.pureTests ++ modules.${module}.otherTests;
  testModules = filter (m: testsIn m != [ ]) (attrNames modules);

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
    ) { };

  testFilesDir = pkgs.linkFarm "kelp-test-files" testFiles;

  # The copy of the project that tests work in, without the project's modules:
  # they are in the binary, and with them here a change of any one would run
  # every test with effects again. A test that reads one names it in testFiles.
  testProject =
    let
      own = lib.mapAttrs' (name: _: lib.nameValuePair (fileOf name) null) (projectModules src);
    in
    builtins.path {
      name = "kelp-project";
      path = src;
      # Where src is reached through a symbolic link, the paths begin otherwise,
      # and the modules stay.
      filter =
        path: _: baseNameOf path != ".git" && !hasAttr (lib.removePrefix "${toString src}/" path) own;
    };

  # What holds for the tests of a module however they were built. Those with
  # effects run in a copy of the project's files.
  testFlags =
    module:
    [
      # Of the build's tools a test sees Go alone, whatever the link needs.
      "--path"
      "${pkgs.go}/bin"
      # A step gives the same whenever it runs.
      "--seed"
      (toString testSeed)
    ]
    ++ lib.optionals (modules.${module}.otherTests != [ ]) [
      "--project"
      "${testProject}"
    ]
    ++ timeout;
  testEnv =
    module:
    lib.optionalAttrs (modules.${module}.otherTests != [ ] && testFiles != { }) {
      KELP_TEST_FILES = "${testFilesDir}";
    };

  # A module's tests are one step, which links them in memory, runs them and
  # writes their results. They share the binary, so a change that reaches one
  # reaches all, and a binary in the store would be most of what a build writes.
  # more are flags, and the tests to run when not all.
  testRun =
    module: more:
    (programOf [ module ]).link "test" "kelp-test-${module}" (
      [
        "--main"
        module
      ]
      ++ flags "--expect" modules.${module}.pureTests
      ++ testFlags module
      ++ more
    ) (testEnv module);

  # The same for a release build, which the go command makes of the whole program
  # and so of another derivation.
  releaseTestBinary =
    module: whole "kelp-release-tests-${module}" (projectStep "release-tests" module [ ]);
  releaseTestRun =
    module: more:
    stepWith "kelp-release-test-${module}" (
      [
        "run-tests"
        "--tests"
        "${releaseTestBinary module}"
      ]
      ++ testFlags module
      # Without a name, all but none.
      ++ lib.optional (filter (word: !lib.hasPrefix "--" word) more == [ ]) "--except"
      ++ more
    ) (ownStep // testEnv module);

  # The tests of all modules are the steps that run makes of each, with their
  # results together. Not one build of them all: in a release build that is a
  # program of many times the size, which Go does not get done in a large project.
  allTests =
    run: more:
    pkgs.runCommandLocal "kelp-tests-${name}"
      {
        steps = map (module: run module more) testModules;
        passAsFile = [ "steps" ];
      }
      ''
        mkdir "$out"
        for step in $(cat "$stepsPath"); do cat "$step/results.jsonl"; done >"$out/results.jsonl"
      '';

  # By the parts of their modules' names, what of makes of each.
  tree =
    of:
    lib.foldl' (
      all: module: lib.recursiveUpdate all (lib.setAttrByPath (lib.splitString "." module) (of module))
    ) { };

  # <Module> runs the tests of a module, and <Module>.<test> one. A test comes
  # before what Nix has of the same name in a derivation, but for what it builds
  # by, which looks like the name of a test in "type" alone.
  testsBy =
    run:
    tree (
      module:
      let
        all = run module [ ];
      in
      all
      // lib.genAttrs (testsIn module) (t: run module [ t ])
      // {
        inherit (all)
          type
          drvPath
          outPath
          outputName
          ;
      }
    ) testModules;

  # Without a module, all of them. What is wanted stands before the module: these
  # words have small letters and modules capital ones, so none is taken for another,
  # and no test's name for a word.
  reporting =
    run: module: more:
    run module ([ "--report" ] ++ more);
  test =
    allTests testRun [ ]
    // testsBy testRun
    // {
      results = allTests testRun [ "--report" ] // testsBy (reporting testRun);
      release =
        allTests releaseTestRun [ ]
        // testsBy releaseTestRun
        // {
          results = allTests releaseTestRun [ "--report" ] // testsBy (reporting releaseTestRun);
        };
    };

  # Everything that is wrong in the project, whichever program uses it.
  checkWith =
    more:
    stepWith "${name}-check" (
      [
        "check"
        "--source"
        "${kelpSources}"
        "--project"
        "${goProject}"
      ]
      ++ lib.optionals (goPaths != [ ]) [
        "--go-packages"
        "${foundGoPackages}"
      ]
      ++ [
        "--known"
        "${known}"
      ]
      ++ more
    ) (ownStep // packageEnv);
  check = checkWith [ ] // {
    results = checkWith [ "--report" ];
  };
  # What the check finds out about the modules of the compiler. It is the same
  # after every edit but one that imports another of them.
  known = stepWith "kelp-known" (
    [
      "known"
      "--project"
      "${goProject}"
    ]
    ++ lib.optionals (goPaths != [ ]) [
      "--go-packages"
      "${foundGoPackages}"
    ]
    ++ lib.naturalSort (filter shipped (map (m: m.module) reached))
  ) ownStep;

  kelpSources = toFile "kelp-sources" (import ./sources.nix { inherit lib; } src);
  packageEnv = lib.optionalAttrs (used != [ ]) { KELP_PACKAGES = packagePath; };

  doc = stepWith "${name}-doc" [
    "doc"
    "--source"
    "${kelpSources}"
  ] (ownStep // packageEnv);

  # bench.<Module> is a program that measures: a step that runs once, beside
  # others, would measure little.
  bench = tree (
    module:
    pkgs.writeShellScriptBin "bench-${module}" ''
      exec ${lib.getExe kelp} compile-module run-bench --tests ${
        whole "kelp-bench-${module}" (projectStep "bench" module [ ])
      } "$@"
    ''
  ) (filter (m: modules.${m}.hasBenches) (attrNames modules));

  # A check for each pure test, and one for the other tests of a module, all of
  # them the module's step.
  testsOf =
    module:
    let
      value = testRun module [ ];
    in
    map (test: {
      name = "${module}.${test}";
      inherit value;
    }) modules.${module}.pureTests
    ++ lib.optional (modules.${module}.otherTests != [ ]) {
      name = "${module}-other";
      inherit value;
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
    ] { }
    // {
      inherit (program) modules;
    };

  # A release build is one derivation: it compiles the program as a whole, and
  # Go's standard library comes compiled, and is read where it is.
  release =
    name: main:
    whole name (
      projectStep "release" main [
        "--name"
        name
      ]
    );
  # The same for another system, with the Go compiler of this one. There is no C
  # compiler for that system here, so the step refuses a program that needs C.
  releaseFor =
    system: name: main:
    let
      platform = lib.systems.elaborate system;
      target = { inherit (platform.go) GOOS GOARCH; };
    in
    (release name main).overrideAttrs (
      target
      // {
        CGO_ENABLED = "0";
        buildInputs = [ ];
        goCache = import ./go-std-cache.nix {
          inherit pkgs target;
          erasing = erases && erasesOn platform;
        };
        # The tools of this system know no programs of another, and one for macOS
        # has a signature over all of it.
        dontStrip = true;
        dontPatchELF = true;
      }
    );
  # So is the Go package of a library.
  library =
    more: name:
    {
      module,
      path ? null,
      c ? null,
    }:
    if !hasAttr module modules then
      throw "kelp: there is no file ${fileOf module} for the library ${name}"
    else
      whole name (
        projectStep "library" module (
          [
            "--name"
            name
          ]
          ++ lib.optionals (path != null) [
            "--go-path"
            path
          ]
          ++ lib.optionals (c != null) [
            "--c"
            c
          ]
          ++ more
        )
      );
  # The command of a step that takes the project and one module of it.
  projectStep =
    step: module: more:
    "kelp compile-module ${step} --source ${kelpSources} --project . --main ${module} ${lib.escapeShellArgs more} --out \"$out\"";
  whole =
    name: command:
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
      goCache = goStdCache;
      # An installed program does not bring what it was made with.
      disallowedReferences = [
        kelp
        pkgs.go
      ];
      buildPhase = ''
        runHook preBuild
        export HOME=$TMPDIR GOPROXY=off
        ${goCaches.use [ "$goCache" ]}
        ${lib.optionalString (hash != null) "ln -s ${goModules} vendor"}
        ${lib.optionalString (goMod != src + "/go.mod") "cp ${goModFile} go.mod"}
        ${command}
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
    cross = system: programs (releaseFor system);
    # The same of the Go packages of the libraries.
    libraries = {
      development = lib.mapAttrs (library [ ]) libraries;
      release = lib.mapAttrs (library [ "--release" ]) libraries;
    };
    # The tests of every module of the project, as checks for a flake.
    inherit checks;
    # What is asked for by name while working on the project.
    inherit
      check
      test
      doc
      bench
      ;
    # The project's Go modules, as a vendor directory.
    inherit goModules;
    # The files that tests with effects find.
    inherit testProject;
    # The binary that runs a module's tests, for those that run them elsewhere.
    testBinaries = lib.genAttrs testModules testBinary;
    releaseTestBinaries = lib.genAttrs testModules releaseTestBinary;
    # Every module of the project, also those no program uses.
    types = pkgs.writeText "${name}-types" (
      concatStringsSep "\n" (
        lib.mapAttrsToList (_: m: "${m.impl}") (programOf (attrNames modules)).modules
      )
    );
    # What every project builds the same way, however little of it a project
    # uses: Kelp's CI builds it once and publishes it.
    shared = [
      goStd
      goStdCache
      goCaches.program
      runtime
    ]
    ++ lib.concatMap (m: [
      m.out
      m.archive
    ]) (lib.attrValues std.apis);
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
  }
