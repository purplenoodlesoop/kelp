# The modules of the project in a directory as one text, which a step gets as a
# file: Nix takes much longer to copy a directory of thousands. For each it has a
# line with the lengths of its path and of its text, then both
# (internal/driver/sources.go). Every go.mod is in it too, since one below another
# says that its directory is another project.
{ lib }:
let
  inherit (builtins)
    attrNames
    match
    readDir
    readFile
    stringLength
    ;

  # valid says whether the directories above can be parts of a module's name. A
  # file that is no module is an error whatever is in it, so its text is left out.
  walk =
    prefix: valid: dir:
    let
      entries = readDir dir;
    in
    lib.concatMapStrings (
      name:
      let
        path = prefix + name;
        file = dir + "/${name}";
        text =
          if name == "go.mod" || valid && match "[A-Z][A-Za-z0-9_]*[.]kelp" name != null then
            readFile file
          else
            "";
      in
      if entries.${name} == "directory" then
        # Those that kelp does not look into.
        lib.optionalString (match "[._].*|testdata|vendor" name == null) (
          walk "${path}/" (valid && match "[A-Z][A-Za-z0-9_]*" name != null) file
        )
      else
        lib.optionalString (
          name == "go.mod" || lib.hasSuffix ".kelp" name
        ) "${toString (stringLength path)} ${toString (stringLength text)}\n${path}${text}"
    ) (attrNames entries);
in
walk "" true
