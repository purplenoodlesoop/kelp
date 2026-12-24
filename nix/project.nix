# kelp.lib.project: the flake outputs of a Kelp project, for every system
# (SPEC.md section 17, "Projects"). The result is a plain set, so a flake made
# some other way can take its parts, .packages.<system> and the others.
{ self, nixpkgs }:
let
  inherit (nixpkgs) lib;

  # A flake input made with kelp.lib.project, or the same set written by hand.
  toPackage =
    input:
    input.lib.kelpPackage or (
      if input ? kelpPackage then
        input.kelpPackage
      else
        throw "kelp: ${
          toString (input.outPath or "a value in packages")
        } is not a Kelp package: its flake was not made with kelp.lib.project"
    );

  modulePath =
    package:
    let
      found = lib.concatMap (
        l:
        let
          m = builtins.match "module[ \t]+\"?([^\" \t]+).*" l;
        in
        if m == null then [ ] else m
      ) (lib.splitString "\n" (builtins.readFile (package.src + "/go.mod")));
    in
    builtins.head found;

  # The packages and those they use, each once.
  closure =
    packages:
    let
      node =
        package:
        let
          name = modulePath package;
        in
        {
          key = "${name} ${
            builtins.path {
              name = "kelp-package";
              path = package.src;
              filter = path: _: baseNameOf path != "_kelp" && baseNameOf path != ".git";
            }
          }";
          inherit name package;
        };
      all = builtins.genericClosure {
        startSet = map node (map toPackage packages);
        operator = n: map node (map toPackage n.package.packages);
      };
      byName = lib.groupBy (n: n.name) all;
      twice = lib.filterAttrs (_: ns: builtins.length ns > 1) byName;
    in
    if twice != { } then
      throw "kelp: two versions of the package ${lib.head (lib.attrNames twice)} are used; make one input follow the other (inputs.a.inputs.b.follows = \"b\")"
    else
      map (n: n.package) all;

  # Some settings differ between systems and are then functions of nixpkgs.
  forPkgs = pkgs: value: if lib.isFunction value then value pkgs else value;
in
{
  # The directory with go.mod and the Kelp modules.
  src,
  # The entry module, "Main"; or several, { server = "Server"; ctl = "Ctl"; };
  # or null for none.
  main ? null,
  # Go packages made of Kelp modules, for programs in Go and C to call (SPEC.md
  # section 9, "Kelp called from Go"):
  #
  #   libraries.edge = {
  #     module = "Edge";                # the module with the function library
  #     path = "example.org/app/edge";  # the import path; this name in the
  #                                     # project's Go module unless it is given
  #     c = "edge";                     # what the names of C functions begin
  #                                     # with; none are made unless it is given
  #   };
  libraries ? { },
  # The Kelp packages the project uses: flake inputs.
  packages ? [ ],
  # The C libraries that its Go packages use, [ ... ] or pkgs: [ ... ].
  cgoInputs ? [ ],
  # Files for tests by name, { ... } or pkgs: { ... }. Tests find them in the
  # directory that the variable KELP_TEST_FILES names.
  testFiles ? { },
  # The longest a test may take, "90s", or "0" for no limit; null for 30 seconds.
  testTimeout ? null,
  # The seed of the properties. The tests of a module that did not change are
  # not run again, and those that are run try the same inputs, until this says
  # otherwise.
  testSeed ? 0,
  # The systems to build for.
  systems ? lib.attrNames self.packages,
}:
let
  name = lib.last (
    lib.splitString "/" (modulePath {
      inherit src;
    })
  );
  mains =
    if main == null then
      { }
    else if lib.isString main then
      { ${name} = main; }
    else
      main;
  uses = closure packages;
  twice = lib.attrNames (builtins.intersectAttrs mains libraries);

  perSystem =
    system:
    let
      pkgs = nixpkgs.legacyPackages.${system};
      inherit (self.packages.${system}) kelp;
      cLibraries = forPkgs pkgs cgoInputs ++ lib.concatMap (p: forPkgs pkgs p.cgoInputs) uses;
      project = import ./program.nix { inherit pkgs kelp; } {
        inherit
          src
          mains
          name
          testTimeout
          testSeed
          libraries
          ;
        packages = map (p: p.src) uses;
        cgoInputs = cLibraries;
        testFiles = forPkgs pkgs testFiles;
      };
      withRelease =
        built: built.development // lib.mapAttrs' (n: lib.nameValuePair "${n}-release") built.release;
      # The program itself, or all of them.
      whole =
        programs:
        if builtins.length (lib.attrValues programs) == 1 then
          lib.head (lib.attrValues programs)
        else
          pkgs.symlinkJoin {
            inherit name;
            paths = lib.attrValues programs;
          };
      sources = lib.fileset.toSource {
        root = src;
        fileset = lib.fileset.fileFilter (file: file.hasExt "kelp") src;
      };
    in
    {
      packages =
        if twice != [ ] then
          throw "kelp: ${lib.head twice} is both a program and a library; give one of them another name"
        else
          withRelease project.libraries
          // lib.optionalAttrs (mains != { }) (
            withRelease project
            // {
              default = whole project.development;
              release = whole project.release;
            }
          );
      checks =
        project.checks
        // {
          inherit (project) types check;
          format = pkgs.runCommandLocal "${name}-format" { } ''
            cd ${sources}
            ${lib.getExe kelp} fmt --check .
            touch "$out"
          '';
        }
        // lib.mapAttrs' (n: lib.nameValuePair "program-${n}") project.development
        // lib.mapAttrs' (n: lib.nameValuePair "library-${n}") project.libraries.development;
      legacyPackages = {
        inherit (project)
          check
          test
          doc
          bench
          ;
        cross = lib.genAttrs systems (
          other: if other == system then project.release else project.cross other
        );
      };
      devShells.default = pkgs.mkShell (
        {
          inherit name;
          packages = [
            kelp
            pkgs.pkg-config
          ];
          buildInputs = cLibraries;
          # kelp downloads nothing; Go does, once, into its own cache.
          shellHook = ''
            if [ -f go.sum ] && [ ! -d vendor ]; then
              ${lib.getExe pkgs.go} mod download || echo "kelp: the Go modules could not be downloaded" >&2
            fi
          '';
        }
        // project.shellVariables
      );
      formatter = pkgs.writeShellScriptBin "kelp-fmt" ''
        ${lib.getExe kelp} fmt "''${@:-.}"
        status=$?
        # Nix sees only what git knows, and cannot say what it does not see. This
        # runs in the working tree.
        unknown=$(git ls-files --others --exclude-standard -- '*.kelp' 2>/dev/null || true)
        if [ -n "$unknown" ]; then
          printf 'kelp: git does not know these files, so Nix does not see them; run "git add" on them:\n%s\n' "$unknown" >&2
        fi
        exit "$status"
      '';
      apps.deps = {
        type = "app";
        program = lib.getExe (
          import ./deps.nix {
            inherit pkgs;
            inherit (project) deps;
          }
        );
        meta.description = "Bring go.mod, go.sum and vendor.hash up to date with the imports";
      };
    };

  each = lib.genAttrs systems perSystem;
in
{
  packages = lib.mapAttrs (_: s: s.packages) each;
  checks = lib.mapAttrs (_: s: s.checks) each;
  # nix build .#check, .#check.results, .#test.<Module>, .#test.<Module>.<test>, and
  # .#test.results, .#test.release and .#test.release.results before a module
  # likewise; .#doc, nix run .#bench.<Module>, and
  # .#cross.<system>.<program>, a release for another system.
  legacyPackages = lib.mapAttrs (_: s: s.legacyPackages) each;
  devShells = lib.mapAttrs (_: s: s.devShells) each;
  formatter = lib.mapAttrs (_: s: s.formatter) each;
  apps = lib.mapAttrs (_: s: s.apps) each;
  # What another project needs to use this one as a package.
  lib.kelpPackage = { inherit src packages cgoInputs; };
}
