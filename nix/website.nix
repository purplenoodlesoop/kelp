{
  lib,
  pkgs,
  ...
}:
let
  root = ../website;
  src = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.unions [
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
  };
  nodejs = pkgs.nodejs_24;
  website = pkgs.buildNpmPackage {
    pname = "kelp-website";
    version = "0.1.0";
    inherit src nodejs;
    npmDeps = pkgs.fetchNpmDeps {
      inherit src;
      name = "kelp-website-npm-deps";
      hash = "sha256-ICFDYudYsWp87vMfVnetvS9mMVdFunD3D8wNTvkjV+o=";
    };
    npmBuildScript = "build";
    dontNpmInstall = true;
    preBuild = ''
      export HOME="$TMPDIR"
      npm run check
      npm run lint
      npm run fmt:check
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
