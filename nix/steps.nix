# What the steps of each module are given (SPEC.md section 17, "Per-module
# Nix"), worked out from the sources alone. program.nix makes the derivations.
{ lib }:
let
  inherit (builtins)
    attrNames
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

  # Plain searches take a fraction of the time of regular expressions.
  has = needle: text: builtins.replaceStrings [ needle ] [ "" ] text != text;

  # The names between a dot and a parenthesis.
  dotCalls =
    text:
    lib.unique (
      concatMap (m: if lib.isList m then m else [ ]) (builtins.split "[.](_*[a-z][A-Za-z0-9_]*)[(]" text)
    );

  # Evaluates values before next. Evaluators that use several cores do so for the
  # elements of what they write as JSON, and here they have one per module.
  ahead = values: next: builtins.seq (builtins.toJSON (map (v: builtins.deepSeq v 0) values)) next;

  prelude = "Std.Prelude";

  fileOf = module: lib.replaceStrings [ "." ] [ "/" ] module + ".kelp";
  isStd = lib.hasPrefix "Std.";
  shipped = name: isStd name || lib.hasPrefix "Lib." name;

  # Those that declare the functions of the built-in types, as TypeModules of
  # internal/check: a value of such a type has them after a dot. Those of
  # Go's types are in Std.Go, for a module that imports a Go package.
  # A Go test compares the list with the compiler's (check.TypeModules).
  typeModules = map (n: "Std.${n}") [
    "Array"
    "Char"
    "Float"
    "Float32"
    "Int"
    "Int16"
    "Int32"
    "Int8"
    "String"
    "UInt16"
    "UInt32"
    "UInt64"
    "UInt8"
  ];

  # The modules and the Go packages that imports name, with those that no module
  # has to import.
  sides =
    name: imports:
    let
      of = kind: lib.unique (map (i: i.path) (filter (i: i.kind == kind) imports));
    in
    {
      deps = lib.unique (
        lib.optional (name != prelude) prelude
        ++ lib.optionals (!isStd name) typeModules
        ++ lib.optional (!isStd name && of "go" != [ ]) "Std.Go"
        ++ of "kelp"
      );
      go = of "go";
    };
in
{
  inherit ahead fileOf shipped;

  # Reads modules, given as files by name.
  scan =
    package: files:
    let
      modules = mapAttrs (
        name: file:
        let
          text = readFile file;
          found = reduce text;
        in
        found // sides name found.imports // { inherit text package; }
      ) files;
    in
    ahead (lib.mapAttrsToList (_: m: m.deps) modules) modules;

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
                  "the project; if the file exists, git does not know it: run git add"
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

      # Classes by name alone, since a module may name one of any that it imports.
      classes = lib.groupBy (c: c.name) (concatMap (m: m.classes) (lib.attrValues known));
      simple = name: hasAttr name classes && lib.all (c: c.simple) classes.${name};
      methods = name: concatMap (c: c.methods) classes.${name} or [ ];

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

      reduced = mapAttrs (_: m: m.interface { inherit variants simple methods; }) (
        lib.filterAttrs (name: _: !whole name) known
      );

      # The modules whose generic functions, which are in a step of their own,
      # come with an import of a module: it can re-export those of others.
      apart =
        module:
        lib.optional (reduced.${module}.without or [ ] != [ ]) module
        ++ concatMap apart known.${module}.exports or [ ];
      # The modules that have a generic function of a name, and the modules below
      # each: a call with a dot, x.f(y), names neither the module of x's type nor
      # an import of it.
      having = lib.zipAttrs (lib.mapAttrsToList (m: i: lib.genAttrs i.without (_: m)) reduced);
      below = mapAttrs (
        _: m: lib.foldl' (all: d: all // below.${d} // { ${d} = null; }) { } m.deps
      ) known;
      # The functions of having that each calls with a dot. "unreachable" is what
      # a part of its text has in place of the rest.
      calls = mapAttrs (
        _: m: filter (f: hasAttr f having) (lib.unique (dotCalls m.text ++ [ "unreachable" ]))
      ) known;
      # Those whose generic functions a text of the module, all of it or a part,
      # may mention.
      genericsIn =
        name: text:
        lib.unique (
          concatMap apart (
            known.${name}.mentions (m: concatMap (from: reduced.${from}.without) (apart m)) text
          )
          ++ concatMap (f: filter (m: hasAttr m below.${name}) having.${f}) (
            filter (f: has ".${f}(" text) calls.${name}
          )
        );

      # What the modules above each take of its code, as pieces that are found by the
      # names of functions, and what each piece takes in its turn. A call x.f(y) says
      # no more than the name.
      published = lib.filterAttrs (_: p: p != null) (
        mapAttrs (_: m: m.publish { inherit variants simple methods; }) (
          lib.filterAttrs (name: _: !whole name) known
        )
      );
      pieces = mapAttrs (
        module: p:
        lib.imap0 (at: piece: {
          key = "${module} ${toString at}";
          inherit module piece;
          inherit (piece) plain;
        }) p.pieces
      ) published;
      named = mapAttrs (
        _: ps: lib.zipAttrs (concatMap (p: map (n: { ${n} = p; }) p.piece.names) ps)
      ) pieces;
      naming = lib.zipAttrs (lib.mapAttrsToList (_: ps: mapAttrs (_: p: p) ps) named);
      taken =
        module: mentioned:
        let
          of = known.${module};
          here = p: p.module == module || hasAttr p.module below.${module};
          anywhere =
            names: concatMap (concatMap (filter here)) (lib.attrValues (builtins.intersectAttrs names naming));
        in
        lib.concatLists (lib.attrValues (builtins.intersectAttrs mentioned.own (named.${module} or { })))
        ++ anywhere mentioned.others
        ++ concatMap (
          call:
          let
            parts = lib.splitString "." call;
            before = head parts;
            name = lib.last parts;
            from = of.qualified.${before} or null;
            everywhere = anywhere { ${name} = null; };
          in
          if from == null then
            lib.optionals (hasAttr before classes) everywhere
          else
            named.${from}.${name} or (lib.optionals (known.${from}.exports or [ ] != [ ]) everywhere)
        ) (attrNames mentioned.qualified);
      # The generic functions that the code of each can lead to, which whoever takes it calls where it makes
      # no copy of its own: they need not be mentioned there.
      leading = mapAttrs (
        name: p: lib.optional (reduced.${name}.without != [ ]) name ++ genericsIn name p.reduced
      ) published;
      takes = mapAttrs (
        module: ps: lib.listToAttrs (map (p: lib.nameValuePair p.key (taken module p.piece.mentioned)) ps)
      ) pieces;
      takenBy =
        name:
        let
          # Handlers are followed through any number of modules. Of functions that take
          # none, one that another of them calls is taken too, and not what that one
          # calls in a third module, or what a module is given would grow with the
          # project.
          from =
            p: q:
            let
              far = if q.plain && q.module != p.module then p.far + 1 else p.far;
            in
            q
            // {
              piece = q.key;
              key = "${q.key} ${toString far}";
              inherit far;
            };
          next = p: pieces: filter (q: q.far <= 2) (map (from p) pieces);
          here = {
            module = name;
            far = 0;
          };
          reached = genericClosure {
            startSet = next here (taken name known.${name}.mentioned);
            operator = p: next p takes.${p.module}.${p.piece};
          };
        in
        attrNames (removeAttrs (lib.genAttrs (map (p: p.module) reached) (_: null)) [ name ]);

      interface = mapAttrs (
        name: m:
        if whole name then
          step name m // { inherit (m) foreign; }
        else
          let
            i = reduced.${name};
          in
          step name (sides name i.imports)
          // {
            inherit (m) foreign;
            inherit (i) reduced without;
            generics = genericsIn name i.reduced;
          }
      ) known;
    in
    {
      inherit interface;
      # The generic functions of the modules that have some apart.
      generic = mapAttrs (
        name: i:
        step name (sides name i.generic.imports)
        // {
          inherit (i.generic) reduced;
          generics = genericsIn name i.generic.reduced;
        }
      ) (lib.filterAttrs (_: i: i.generic != null) reduced);
      published = mapAttrs (
        name: p: step name (sides name p.imports) // { inherit (p) reduced; }
      ) published;
      implementation = mapAttrs (
        name: m:
        step name m
        // lib.optionalAttrs (!whole name) rec {
          generics = lib.unique (genericsIn name m.text ++ concatMap (from: leading.${from}) published);
          published = takenBy name;
        }
      ) known;
    };
}
