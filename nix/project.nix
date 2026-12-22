# kelp.lib.project: the flake outputs of a Kelp project, for every system
# (SPEC.md section 17, "Projects"). The result is a plain set, so a flake made
# some other way can take .packages.<system> and .checks.<system> from it.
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
  # or null for a library.
  main ? null,
  # The Kelp packages the project uses: flake inputs.
  packages ? [ ],
  # The C libraries that its Go packages use, [ ... ] or pkgs: [ ... ].
  cgoInputs ? [ ],
  # Files for tests by name, { ... } or pkgs: { ... }. Tests find them in the
  # directory that the variable KELP_TEST_FILES names.
  testFiles ? { },
  # The longest a test may take, "90s"; null for the default of kelp test.
  testTimeout ? null,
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

  perSystem =
    system:
    let
      pkgs = nixpkgs.legacyPackages.${system};
      inherit (self.packages.${system}) kelp;
      libraries = forPkgs pkgs cgoInputs ++ lib.concatMap (p: forPkgs pkgs p.cgoInputs) uses;
      project = import ./program.nix { inherit pkgs kelp; } {
        inherit
          src
          mains
          name
          testTimeout
          ;
        packages = map (p: p.src) uses;
        cgoInputs = libraries;
        testFiles = forPkgs pkgs testFiles;
      };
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
      packages = lib.optionalAttrs (mains != { }) (
        project.development
        // lib.mapAttrs' (n: lib.nameValuePair "${n}-release") project.release
        // {
          default = whole project.development;
          release = whole project.release;
        }
      );
      checks =
        project.checks
        // {
          inherit (project) types;
          format = pkgs.runCommandLocal "${name}-format" { } ''
            cd ${sources}
            ${lib.getExe kelp} fmt --check .
            touch "$out"
          '';
        }
        // lib.mapAttrs' (n: lib.nameValuePair "program-${n}") project.development;
      devShells.default = pkgs.mkShell (
        {
          inherit name;
          packages = [
            kelp
            pkgs.go
            pkgs.pkg-config
          ];
          buildInputs = libraries;
          # kelp downloads nothing; Go does, once, into its own cache.
          shellHook = ''
            if [ -f go.sum ] && [ ! -d vendor ]; then
              go mod download || echo "kelp: the Go modules could not be downloaded" >&2
            fi
          '';
        }
        // project.shellVariables
      );
      formatter = pkgs.writeShellScriptBin "kelp-fmt" ''
        exec ${lib.getExe kelp} fmt "''${@:-.}"
      '';
      apps.deps = {
        type = "app";
        program = lib.getExe (
          import ./deps.nix {
            inherit pkgs kelp;
            inherit (project) shellVariables;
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
  devShells = lib.mapAttrs (_: s: s.devShells) each;
  formatter = lib.mapAttrs (_: s: s.formatter) each;
  apps = lib.mapAttrs (_: s: s.apps) each;
  # What another project needs to use this one as a package.
  lib.kelpPackage = { inherit src packages cgoInputs; };
}
