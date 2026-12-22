# kelp.lib.<system>.buildProgram: one program of a Kelp project (SPEC.md
# section 17). A whole project is easier with kelp.lib.project.
{ pkgs, kelp }:
let
  inherit (pkgs) lib;
  build = import ./program.nix { inherit pkgs kelp; };
in
{
  # The directory with go.mod and the Kelp modules.
  src,
  # The entry module, "Main" or "Tools.Report"; null for a project that has
  # only tests.
  main ? "Main",
  name ? if main == null then "tests" else lib.toLower (lib.last (lib.splitString "." main)),
  # The hash of the project's Go dependencies; null when they are in vendor/,
  # when their hash is in vendor.hash, or when there are none.
  vendorHash ? null,
  # The C libraries that Go packages of the program use through cgo. Kelp finds
  # out by itself whether cgo is needed.
  cgoInputs ? [ ],
  # The directories of the Kelp packages it uses, and of those they use.
  packages ? [ ],
  # A release build is one derivation: it compiles the program as a whole.
  release ? false,
  # The longest a test may take, "90s"; null for the default of kelp test.
  testTimeout ? null,
  # Files for tests, by name, which find them in the directory that the
  # variable KELP_TEST_FILES names.
  testFiles ? { },
  # Another go.mod than the one in src.
  goMod ? src + "/go.mod",
}:
let
  project = build {
    inherit
      src
      name
      vendorHash
      cgoInputs
      packages
      testTimeout
      testFiles
      goMod
      ;
    mains = lib.optionalAttrs (main != null) { ${name} = main; };
  };
  tests = { inherit (project) checks testBinaries; };
in
if main == null then
  tests
else
  (if release then project.release else project.development).${name} // tests
