{
  lib,
  pkgs,
  ...
}:
let
  root = ../website;
  own = lib.fileset.unions [
    (root + "/package.json")
    (root + "/package-lock.json")
    (root + "/tsconfig.json")
    (root + "/vite.config.ts")
    (root + "/index.html")
    (root + "/.oxlintrc.json")
    (root + "/.oxfmtrc.json")
    (root + "/src")
    (root + "/plugins")
    (root + "/content")
    (root + "/public")
    (root + "/samples")
  ];
  src = lib.fileset.toSource {
    inherit root;
    fileset = own;
  };
  # The highlighter is tested on every Kelp file of the repository.
  tested = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      own
      (root + "/test")
      # The page of the libraries is made from them.
      ../lib
      (lib.fileset.fileFilter (file: file.hasExt "kelp") ../.)
    ];
  };
  nodejs = pkgs.nodejs_24;
  website = pkgs.buildNpmPackage {
    pname = "kelp-website";
    version = "0.2.0";
    inherit nodejs;
    src = tested;
    sourceRoot = "source/website";
    npmDeps = pkgs.fetchNpmDeps {
      inherit src;
      name = "kelp-website-npm-deps";
      hash = "sha256-o3gQmtwfPS4JD7tnru4ROx5zSvsKRnGrBqsnT4+tfVM=";
    };
    npmBuildScript = "build";
    dontNpmInstall = true;
    nativeBuildInputs = lib.optional pkgs.stdenv.hostPlatform.isLinux pkgs.patchelf;
    preBuild = ''
      export HOME="$TMPDIR"
    ''
    # The linter for types comes as a program that looks for the loader of an ordinary Linux.
    + lib.optionalString pkgs.stdenv.hostPlatform.isLinux ''
      for program in node_modules/@oxlint-tsgolint/*/tsgolint; do
        if patchelf --print-interpreter "$program" >/dev/null 2>&1; then
          chmod u+w "$program"
          patchelf --set-interpreter "$(cat "$NIX_CC/nix-support/dynamic-linker")" "$program"
        fi
      done
    ''
    + ''
      npm run check
      npm run lint
      npm run fmt:check
      npm test
    '';
    installPhase = ''
      runHook preInstall
      mkdir -p "$out"
      cp -r dist/. "$out/"
      runHook postInstall
    '';
  };
in
{
  flake.packages.website = website;
  flake.output.checks.website = website;

  tasks.website-dev = {
    description = "Run the website's development server";
    body = ''
      set -euo pipefail
      cd "$(${pkgs.git}/bin/git rev-parse --show-toplevel)/website"
      HOME="$(mktemp -d)"
      export HOME
      ${nodejs}/bin/npm ci --no-fund --no-audit
      ${nodejs}/bin/npm run dev
    '';
  };
}
