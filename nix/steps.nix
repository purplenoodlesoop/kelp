# What the steps of each module are given (SPEC.md section 17, "Per-module
# Nix"), worked out from the sources alone. program.nix makes the derivations.
{ lib }:
let
  inherit (builtins)
    concatMap
    concatStringsSep
    filter
    genericClosure
    hasAttr
    head
    map
    mapAttrs
    readFile
    ;
  reduce = import ./reduce.nix { inherit lib; };

  prelude = "Std.Prelude";

  fileOf = module: lib.replaceStrings [ "." ] [ "/" ] module + ".kelp";
  isStd = lib.hasPrefix "Std.";
  shipped = name: isStd name || lib.hasPrefix "Lib." name;

  # The modules and the Go packages that imports name, with the prelude, which
  # no module writes.
  sides =
    name: imports:
    let
      of = kind: lib.unique (map (i: i.path) (filter (i: i.kind == kind) imports));
    in
    {
      deps = lib.unique (lib.optional (name != prelude) prelude ++ of "kelp");
      go = of "go";
    };
in
{
  inherit fileOf shipped;

  # Reads modules, given as files by name.
  scan =
    package:
    mapAttrs (
      name: file:
      let
        text = readFile file;
        found = reduce text;
      in
      found // sides name found.imports // { inherit text package; }
    );

  # The modules of known that roots need. Fails for one that is missing or
  # imports itself, however indirectly.
  checked =
    known: roots:
    let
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

  # The steps of known, which has every module of a project, the standard
  # library's included. The interface of a module that is whole is compiled from
  # all of its source.
  #
  # An interface is made from what it mentions and not from all imports, so that
  # a change below it stops at the modules that show it to others. The compiler
  # fails when a step asks for something that it was not given.
  plan =
    { known, whole }:
    let
      # The variants of the types that a module declares or re-exports.
      variants =
        module:
        if hasAttr module known then
          known.${module}.variants ++ concatMap variants known.${module}.exports
        else
          [ ];

      # The modules below each whose instances for Go types it sees.
      foreign = mapAttrs (
        _: m: lib.unique (concatMap (d: foreign.${d} ++ lib.optional known.${d}.foreign d) m.deps)
      ) known;

      # The standard modules below each. What Go declares may have their types
      # though nobody imports them: Go.Error is one.
      standard = mapAttrs (
        _: m: lib.unique (concatMap (d: if isStd d then [ d ] ++ standard.${d} else standard.${d}) m.deps)
      ) known;

      # Whether a step may meet a Go value. Std.Go has types of Go's own, the
      # methods of which are Go code like any other.
      sees =
        side: side.go != [ ] || lib.any (d: d == "Std.Go" || !isStd d && interface.${d}.seesGo) side.deps;
      step =
        name: side:
        let
          deps = side.deps ++ foreign.${name};
          seesGo = !isStd name && sees (side // { inherit deps; });
        in
        {
          deps = lib.unique (deps ++ lib.optionals seesGo standard.${name});
          inherit seesGo;
        };

      interface = mapAttrs (
        name: m:
        let
          i = m.interface variants;
        in
        if whole name then
          step name m // { inherit (m) foreign; }
        else
          step name (sides name i.imports)
          // {
            inherit (m) foreign;
            inherit (i) reduced;
          }
      ) known;
    in
    {
      inherit interface;
      implementation = mapAttrs step known;
    };
}
