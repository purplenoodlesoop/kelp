# Reads a Kelp module at evaluation time: its imports, its tests, and its
# source without the bodies that no importer sees, nor the imports that only
# those bodies use.
#
# The reduced source is what importers depend on, so an edit of a body that was
# left out rebuilds none of them. It is found by the canonical layout, where
# exactly the lines that begin a declaration or a comment start in the first
# column. Whatever does not look like that is kept, which costs rebuilds only,
# and kelp compile-module checks the result against the file.
{ lib }:
let
  inherit (builtins)
    any
    concatStringsSep
    elem
    elemAt
    filter
    genericClosure
    head
    isList
    length
    match
    replaceStrings
    split
    stringLength
    substring
    ;

  has = needle: text: replaceStrings [ needle ] [ "" ] text != text;
  count =
    needle: text:
    (stringLength text - stringLength (replaceStrings [ needle ] [ "" ] text)) / stringLength needle;
  startsWith = prefix: text: substring 0 (stringLength prefix) text == prefix;

  trim =
    s:
    let
      last = if s == "" then "" else substring (stringLength s - 1) 1 s;
    in
    if last == "\n" || last == " " then trim (substring 0 (stringLength s - 1) s) else s;

  absent = "Prelude.unreachable(\"\")";

  # A tail call through these classes may be written with an operator or by
  # interpolation, without their name.
  operatorClasses = [
    "Append"
    "Eq"
    "Fractional"
    "Integral"
    "Num"
    "Ord"
    "Show"
  ];

  # The import header alone, for modules whose source is not reduced.
  importOf =
    line:
    let
      foreign = match "import +(go|js) +\"([^\"]+)\".*" line;
      kelp = match "(export +)?import +([A-Za-z0-9_.]+).*" line;
    in
    if foreign != null then
      {
        kind = head foreign;
        path = elemAt foreign 1;
      }
    else if kelp != null then
      {
        kind = "kelp";
        path = elemAt kelp 1;
      }
    else
      null;

  # A declaration is its first line and the indented lines, blank lines and
  # closing brackets after it.
  itemsOf =
    text:
    let
      parts = split "\n([A-Za-z_(/][^\n]*)" ("\n" + text);
      n = (length parts - 1) / 2;
    in
    builtins.genList (i: classify (head (elemAt parts (2 * i + 1))) (elemAt parts (2 * i + 2))) n;

  classify =
    line: rest:
    let
      keyword = match "(import|export|type|opaque|effect|class|instance) .*" line;
      kind = if keyword == null then null else head keyword;
      text = line + rest;
      inLine = match "([^{=]*)([{=]).*" line;
      parts = split "([{=])" text;
      before = if inLine != null then head inLine else head parts;
      mark =
        if inLine != null then
          elemAt inLine 1
        else if length parts > 1 then
          head (elemAt parts 1)
        else
          null;
      types = replaceStrings [ "fn(" "fn[" ] [ "Fn(" "Fn[" ] before;
      generic =
        length (split "[[(<,][[:space:]]*_*[a-z]" types) > 1
        || match "_*[a-z][A-Za-z0-9_]*[ <].*" line != null;
      names = filter (n: n != "fn") (
        map head (filter isList (split "(_*[a-z][A-Za-z0-9_]*)[[(]" before))
      );
      body = trim text;
      complete = substring (stringLength body - 1) 1 body == "}";
    in
    if startsWith "//" line then
      {
        kind = "comment";
        inherit text;
        stray = trim rest != "";
      }
    else if kind == "import" || kind == "export" then
      {
        kind = "import";
        inherit text line;
      }
    else if kind == "class" || kind == "instance" then
      {
        kind = "bodies";
        inherit text;
        class = match "(class|instance) +([A-Za-z0-9_]+[.])*([A-Za-z0-9_]+).*" line;
      }
    else if kind != null then
      {
        kind = "declaration";
        inherit text;
      }
    else if has "//" before || mark == null then
      # A native, or a comment among the parameters.
      {
        kind = "kept";
        inherit text;
        name = null;
      }
    else if mark == "=" then
      {
        kind = if generic then "declaration" else "constant";
        inherit text;
        reduced = "${before}= ${absent}";
      }
    else
      {
        kind = if generic || !complete || names == [ ] then "kept" else "function";
        inherit text before line;
        name = if names == [ ] then null else head names;
        reduced = "${before}{ ${absent} }";
      };

  viewTypes = [
    "Record<"
    "Field<"
    "NoFields"
    "Variants<"
    "Case<"
    "NoCases"
  ];

  # Functions that call each other in tail position are compiled together, so
  # one whose body is left out must not be on a cycle with one whose body is
  # kept. Mentioning a name counts as calling it.
  keptFor =
    items:
    let
      functions = filter (i: i.kind == "function") items;
      generics = filter (i: i.kind == "kept") items;
      members = filter (i: i.kind == "bodies" && has "{" i.text) items;
      calledBy = text: filter (f: has f.name text) functions;
      reach =
        texts:
        genericClosure {
          startSet = map node (lib.concatMap calledBy texts);
          operator = n: map node (calledBy n.item.text);
        };
      node = f: {
        key = f.name;
        item = f;
      };
      classes = map (m: if m.class == null then "Eq" else elemAt m.class 2) members;
      back =
        f:
        any
          (
            n:
            any (g: g.name == null || has g.name n.item.text) generics
            || any (c: elem c operatorClasses || has "${c}." n.item.text) classes
          )
          (genericClosure {
            startSet = [ (node f) ];
            operator = n: map node (calledBy n.item.text);
          });
    in
    if functions == [ ] || generics == [ ] && members == [ ] then
      [ ]
    else
      map (n: n.key) (filter (n: back n.item) (reach (map (i: i.text) (generics ++ members))))
      # Derived instances of other modules are written out from the bodies of
      # the instances for these types and of the functions they call.
      ++ lib.optionals (any (i: any (t: has t i.text) viewTypes) (filter (i: i.kind == "bodies") items)) (
        map (n: n.key) (reach (map (i: i.text) members))
      );

  lines = count "\n";

  importsOf =
    items: filter (i: i != null) (map (i: importOf i.line) (filter (i: i.kind == "import") items));

  keepsBody =
    cyclic: item:
    item.kind == "kept" || item.kind == "bodies" || item.kind == "function" && elem item.name cyclic;

  # The variants that a module's types may have, which an importer that lists
  # the type can name without it. A name too many costs rebuilds only.
  variantsOf =
    items:
    lib.unique (
      lib.concatMap (
        i:
        if i.kind == "declaration" && match "(opaque +)?type .*" (head (split "\n" i.text)) != null then
          map head (filter isList (split "[=|][[:space:]]*(_*[A-Z][A-Za-z0-9_]*)" i.text))
        else
          [ ]
      ) items
    );

  # The words of a text, those in strings among them, which may be code.
  wordsOf =
    text:
    builtins.listToAttrs (
      map (name: {
        inherit name;
        value = null;
      }) (filter (w: !isList w) (split "[^A-Za-z0-9_]+" text))
    );

  # Whether an import may be used where these words are. variants gives the names
  # that listed types bring along.
  uses =
    words: variants: item:
    let
      line = head (split " //" (replaceStrings [ "\n" ] [ " " ] (trim item.text)));
      import = importOf item.line;
      as = match "import .* as +([A-Za-z0-9_]+).*" line;
      listed = match "[^(]*[(](.*)[)].*" line;
      names =
        if listed == null then [ ] else filter (n: !isList n && n != "") (split "[ ,]+" (head listed));
      qualifier = if as != null then head as else lib.last (lib.splitString "." import.path);
    in
    import == null
    || startsWith "export" line
    || has "//" item.text && has "\n" (trim item.text)
    || words ? ${qualifier}
    || any (n: words ? ${n}) names
    || names != [ ] && any (n: words ? ${n}) (variants import.path);

  # Whether a module may have an instance that lies neither with its class nor
  # with its type, which only instances for Go types do. Every module above it
  # sees those, whatever it mentions. An alias is no type of the module.
  foreignIn =
    items:
    let
      names =
        regex: texts: filter (n: n != null) (map (t: lib.mapNullable lib.last (match regex t)) texts);
      flat = item: replaceStrings [ "\n" ] [ " " ] item.text;
      classes = names "class +([A-Za-z0-9_]+).*" (map flat (filter (i: i.kind == "bodies") items));
      types = names "(opaque +)?type +([A-Za-z0-9_]+).*" (
        filter (t: !has "=" t || has "|" t) (map flat (filter (i: i.kind == "declaration") items))
      );
      foreign =
        item:
        let
          of = match "instance +([A-Za-z0-9_.]+) *(< *([A-Za-z0-9_.]+))?.*" (flat item);
        in
        of == null || !elem (head of) classes && !elem (elemAt of 2) types;
    in
    any foreign (filter (i: i.kind == "bodies" && startsWith "instance" i.text) items);

  # Kept bodies stay on their lines, which a crash in them reports.
  render =
    items: cyclic:
    let
      step =
        state: item:
        let
          keep = keepsBody cyclic item;
          text =
            if item.kind == "comment" then
              ""
            else if item.dropped or false then
              item.text + "\n"
            else if keep || item.kind == "declaration" || item.kind == "import" then
              trim item.text + "\n"
            else
              item.reduced + "\n";
          pad = if keep then lib.concatStrings (builtins.genList (_: "\n") (state.at - state.to)) else "";
        in
        rec {
          at = state.at + lines item.text + 1;
          to = state.to + lines pad + lines text;
          out = state.out ++ [
            pad
            text
          ];
          force = builtins.seq at to;
        };
      positioned = any (i: i.kind == "kept" || i.kind == "bodies") items;
      plain =
        item:
        if item.kind == "comment" || item.dropped or false then
          ""
        else if item.kind == "declaration" || item.kind == "import" then
          trim item.text + "\n"
        else
          item.reduced + "\n";
    in
    if positioned then
      lib.concatStrings
        (lib.foldl'
          (
            s: i:
            let
              n = step s i;
            in
            builtins.seq n.force n
          )
          {
            at = 1;
            to = 1;
            out = [ ];
          }
          items
        ).out
    else
      lib.concatStrings (map plain items);
in
text:
let
  items = itemsOf text;
  strays =
    # The left-out bodies are written with the name of the prelude.
    any (i: i.kind == "import" && has "Prelude" i.line) items
    || match "[ \n]*" (head (split "\n[A-Za-z_(/]" ("\n" + text))) == null
    || any (
      i: i.kind == "comment" && i.stray || has "\"\"\"" i.text && lib.mod (count "\"\"\"" i.text) 2 != 0
    ) items;
  functions = filter (i: i ? before) items;
  tests = lib.concatMap (
    i:
    let
      m = match "(_*[a-z][A-Za-z0-9_]*)\\[([^]]*)]\\(\\) *" i.before;
    in
    if m == null then
      [ ]
    else
      [
        {
          name = head m;
          requires = elemAt m 1;
        }
      ]
  ) functions;
in
{
  imports = importsOf items;
  variants = variantsOf items;
  foreign = foreignIn items;
  exports = map (i: i.path) (
    importsOf (filter (i: i.kind == "import" && startsWith "export" i.line) items)
  );
  # What importers depend on: the reduced source, and the imports it has left.
  # variants gives the variants of the types of a module.
  interface =
    variants:
    let
      cyclic = keptFor items;
      words = wordsOf (
        concatStringsSep "\n" (
          map (
            i:
            if i.kind == "import" || i.kind == "comment" then
              ""
            else if keepsBody cyclic i || i.kind == "declaration" then
              i.text
            else
              i.reduced
          ) items
        )
      );
      left = map (
        i:
        if i.kind == "import" && !uses words variants i then
          i
          // {
            # The lines stay, so that what follows is where it was.
            text = lib.concatStrings (builtins.genList (_: "\n") (lines i.text));
            dropped = true;
          }
        else
          i
      ) items;
    in
    if strays then
      {
        reduced = text;
        imports = importsOf items;
      }
    else
      {
        reduced = render left cyclic;
        imports = importsOf (filter (i: !(i.dropped or false)) left);
      };
  pureTests = map (t: t.name) (filter (t: t.requires == "Test") tests);
  # A requirement may be an alias that holds Test.
  mayTest = any (
    t:
    !elem t.requires [
      "Test"
      "Bench"
      "Go"
      "Async"
      "Go, Async"
      "Async, Go"
    ]
  ) tests;
}
