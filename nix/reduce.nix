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
    concatLists
    concatMap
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
  partsOf = text: split "\n([A-Za-z_(/][^\n]*)" ("\n" + text);
  itemsOf =
    parts:
    let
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
      ofVariables = length (split "[[(<,][[:space:]]*_*[a-z]" types) > 1;
      generic = ofVariables || match "_*[a-z][A-Za-z0-9_]*[ <].*" line != null;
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
        # Where importers may not compile the bodies in; that is also up to the
        # class.
        reduced =
          if kind == "instance" && !ofVariables && lib.hasSuffix "{" line && !has "\"\"\"" text then
            withoutMethods line rest
          else
            null;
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
        value = generic;
        inherit text before;
        reduced = "${before}= ${absent}";
      }
    else
      {
        kind = if generic || !complete || names == [ ] then "kept" else "function";
        inherit text before line;
        name = if names == [ ] then null else head names;
        # Compiled into the modules that call it, and into no other.
        generic = generic && complete && names != [ ];
        reduced = "${before}{ ${absent} }";
      };

  # An instance without the bodies of its methods, whose names are the lines
  # with exactly two spaces before them, or null.
  withoutMethods =
    line: rest:
    let
      parts = split "\n  ([a-z_][^\n]*)" rest;
      heads = map head (filter isList parts);
      method =
        head:
        let
          open = match "(_*[a-z][A-Za-z0-9_]*[(][^{(]*[)]) *[{].*" head;
        in
        if open == null then null else "  ${elemAt open 0} { ${absent} }";
      methods = map method heads;
    in
    if methods == [ ] || any (m: m == null) methods then
      null
    else
      "${line}\n${concatStringsSep ",\n" methods}\n}";

  # The classes that a module declares, and whether importers never compile in
  # a method of an instance for a type without variables: none of the methods
  # has type variables but the class's. What does not look so costs rebuilds only.
  classesOf =
    items:
    let
      one =
        i:
        let
          parameter = match "class +[A-Za-z0-9_]+<(_*[a-z][A-Za-z0-9_]*)>.*" (head (split "\n" i.text));
          # A method begins with two spaces, and its type ends where its body begins.
          signatures = map (l: head (split "[{]" (head l))) (
            filter isList (split "\n  ([A-Za-z_(][^\n]*(\n    [^\n]*)*)" i.text)
          );
          variables = map head (
            filter isList (
              concatLists (map (s: split "[[(<,|][[:space:]]*(_*[a-z][A-Za-z0-9_]*)" ("(" + s)) signatures)
            )
          );
        in
        {
          name = elemAt i.class 2;
          methods = concatMap (
            s:
            lib.take 1 (filter (n: n != "fn") (map head (filter isList (split "(_*[a-z][A-Za-z0-9_]*)[[(]" s))))
          ) signatures;
          simple = parameter != null && lib.all (v: v == head parameter || v == "fn") variables;
        };
    in
    map one (filter (i: i.kind == "bodies" && i.class != null && head i.class == "class") items);

  viewTypes = [
    "Record<"
    "Field<"
    "NoFields"
    "Variants<"
    "Case<"
    "NoCases"
  ];

  # Whether a text may call a method of an instance of the class.
  callsClass =
    methods: text: class:
    elem class operatorClasses || has "${class}." text || any (m: has ".${m}(" text) (methods class);
  classOf = i: if i.class == null then "Eq" else elemAt i.class 2;

  # Marks each item whose body is left out: functions, instances whose methods
  # importers do not compile in, and with generics the generic functions. simple
  # says of a class whether its instances can be such.
  #
  # Functions that call each other in tail position are compiled together, so
  # one whose body is left out must not be on a cycle with one whose body stays.
  # Nor may a body that stays call a generic function that does not. Mentioning
  # a name counts as calling it.
  leaveOut =
    {
      simple,
      methods,
      generics,
    }:
    items:
    let
      # Derived instances of other modules are written out from the bodies of
      # the instances for these types and of the functions they call.
      viewed = any (i: i.kind == "bodies" && any (t: has t i.text) viewTypes) items;
      member = i: i.kind == "bodies" && has "{" i.text;
      reducible =
        i:
        i.kind == "function"
        || generics && i.generic or false
        || i.kind == "bodies" && i.reduced != null && !viewed && i.class != null && simple (classOf i);
      numbered = lib.imap0 (at: i: i // { key = toString at; }) items;
      bodies = filter (
        i: i.kind == "function" || i.kind == "kept" && has "{" i.text || member i
      ) numbered;
      stay = filter (i: !reducible i && (i.kind != "declaration" || i.value or false)) (
        bodies ++ filter (i: i.value or false) numbered
      );
      calls =
        text: i:
        if i.kind == "bodies" then
          callsClass methods text (classOf i)
        else
          i.name == null || has i.name text;
      callees = lib.genAttrs' bodies (i: lib.nameValuePair i.key (filter (calls i.text) bodies));
      calledBy = i: callees.${i.key} or (filter (calls i.text) bodies);
      reach =
        startSet:
        genericClosure {
          inherit startSet;
          operator = calledBy;
        };
      reached = lib.genAttrs' bodies (
        i: lib.nameValuePair i.key (lib.genAttrs' (reach (calledBy i)) (n: lib.nameValuePair n.key null))
      );
      stays =
        if stay == [ ] then
          [ ]
        else
          genericClosure {
            startSet = stay;
            operator =
              i: filter (n: reducible n && (n.generic or false || reached.${n.key} ? ${i.key})) (calledBy i);
          }
          ++ lib.optionals viewed (reach (lib.concatMap calledBy (filter member stay)));
      staying = lib.genAttrs' stays (n: lib.nameValuePair n.key null);
    in
    map (i: i // { out = reducible i && !(staying ? ${i.key}); }) numbered;

  # Whether modules above take the body of a function to make versions of it, as
  # published of internal/opt has it: a generic one, one that takes a function or a
  # handler, and a small one. This finds more of them, which costs rebuilds only, or
  # fewer, which costs speed.
  published =
    i:
    i.generic or false
    || (
      i.kind == "function"
      && !isTest i.before
      && (
        has "fn(" i.before
        || has "fn[" i.before
        || handles i.before
        || changes i.before
        || bodyLength i <= smallText
        || bodyLength i <= straightText && straight i
      )
    );
  # Whether a function can return what it is given in a changed form, as changing of
  # internal/opt has it, by the names of the types alone.
  changes =
    before:
    let
      # The type of the result, and the parameters.
      parts = match "([^a-z_(]*[A-Z(].*[^A-Za-z0-9_.<(,])_*[a-z][A-Za-z0-9_]*([[][^]]*[]])?([(].*)" (
        replaceStrings [ "\n" ] [ " " ] before
      );
      typesIn = text: filter (w: !isList w && match "[A-Z].*" w != null) (split "[^A-Za-z0-9_]+" text);
      back = filter (t: !elem t withoutStorage) (typesIn (head parts));
    in
    parts != null && back != [ ] && any (t: elem t back) (typesIn (lib.last parts));
  withoutStorage = [
    "Bool"
    "Bytes"
    "Char"
    "Date"
    "Duration"
    "Float"
    "Float32"
    "Instant"
    "Int"
    "Int16"
    "Int32"
    "Int64"
    "Int8"
    "Option"
    "Result"
    "String"
    "UInt16"
    "UInt32"
    "UInt64"
    "UInt8"
  ];
  smallText = 250;
  smallInstance = 800;
  straightText = 1200;
  bodyLength = i: stringLength i.text - stringLength i.before;
  # One that only looks at values and works with numbers. It has no function, no
  # array and no text that is put together, and it does not call itself.
  straight =
    i:
    let
      body = substring (stringLength i.before) (stringLength i.text) i.text;
    in
    !has "[" body
    && !has "++" body
    && !has "\${" body
    && !has i.name body
    && match ".*[(=,] ?[(][^()]*[)] ->.*" (replaceStrings [ "\n" ] [ " " ] body) == null;
  # The names in the brackets of a function, and what follows them, or null.
  requirementsOf =
    before:
    let
      found = match "[^[]*[a-z0-9A-Z_][[]([^]]*)[]][[:space:]]*[(](.*)" before;
    in
    lib.mapNullable (f: {
      names = filter (w: !isList w && w != "") (split "[^A-Za-z0-9_.]+" (head f));
      after = elemAt f 1;
    }) found;
  handles =
    before:
    let
      r = requirementsOf before;
    in
    r != null && any (n: n != "Go" && n != "Async") r.names;
  # Nothing calls a test.
  isTest =
    before:
    let
      r = requirementsOf before;
    in
    r != null
    && any (n: n == "Test" || n == "Bench") r.names
    && match "[)][[:space:]]*" r.after != null;

  # A private function that one place alone calls, in a function that is taken, is a
  # part of it with a name.
  withParts =
    marked:
    let
      isPart =
        i:
        i.out
        && i.kind == "function"
        && startsWith "_" i.name
        && !isTest i.before
        && bodyLength i <= straightText;
      parts = filter isPart marked;
      called =
        i:
        let
          users = filter (u: u.kind != "comment" && has i.name u.text && u.text != i.text) marked;
        in
        length users == 1 && !(head users).out && keepsBody (head users);
      ready = lib.genAttrs (map (i: i.name) (filter called parts)) (_: null);
    in
    if parts == [ ] || ready == { } then
      marked
    else
      withParts (
        map (i: if i.out && ready ? ${toString (i.name or "")} then i // { out = false; } else i) marked
      );

  lines = count "\n";

  importsOf =
    items: filter (i: i != null) (map (i: importOf i.line) (filter (i: i.kind == "import") items));

  # The same of a whole text, without reading the rest of it: they are all that
  # the check step of a project needs of most modules. A regular expression
  # takes long over a text, so it is only given the beginning, when a plain
  # search finds no import in what follows.
  importsIn =
    text:
    let
      within =
        size:
        let
          found = split "\n((import|export) [^\n]*)" ("\n" + substring 0 size text);
          # An import may begin with the last seven characters before the cut.
          rest = substring (size - 7) (stringLength text) text;
        in
        if size >= stringLength text then
          found
        # The last piece is empty when an import ends where the text is cut.
        else if has "\nimport " rest || has "\nexport " rest || lib.last found == "" then
          within (3 * size)
        else
          found;
    in
    filter (i: i != null) (map (l: importOf (head l)) (filter isList (within 200)));

  keepsBody =
    item: (item.kind == "kept" || item.kind == "bodies" || item.kind == "function") && !item.out;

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
    words:
    { variants, methods }:
    item:
    let
      line = head (split " //" (replaceStrings [ "\n" ] [ " " ] (trim item.text)));
      import = importOf item.line;
      listed = match "[^(]*[(](.*)[)].*" line;
      names =
        if listed == null then [ ] else filter (n: !isList n && n != "") (split "[ ,]+" (head listed));
    in
    import == null
    || startsWith "export" line
    || has "//" item.text && has "\n" (trim item.text)
    || words ? ${qualifierOf item}
    || any (n: words ? ${n}) names
    || names != [ ] && any (n: words ? ${n}) (variants import.path)
    # A method of a listed class is called with a dot, x.f(y).
    || any (n: any (m: words ? ${m}) (methods n)) names;

  # The name that an import gives to its module.
  qualifierOf =
    item:
    let
      line = head (split " //" (replaceStrings [ "\n" ] [ " " ] (trim item.text)));
      as = match "import .* as +([A-Za-z0-9_]+).*" line;
    in
    if as != null then head as else lib.last (lib.splitString "." (importOf item.line).path);

  # The names of functions that a text may mention, as sets: those of its own module,
  # those after the name of a module, as "Module.name", and those after a value.
  mentionedIn =
    text:
    let
      setOf =
        names:
        builtins.listToAttrs (
          map (name: {
            inherit name;
            value = null;
          }) names
        );
      # Each once, before anything is asked of it.
      words = lib.partition (has ".") (
        builtins.attrNames (setOf (filter builtins.isString (split "[^A-Za-z0-9_.]+" text)))
      );
      calls = lib.partition (c: match "[A-Z].*" c != null) (
        concatMap (
          w:
          let
            parts = filter builtins.isString (split "[.]" w);
          in
          filter (c: match "[^.]*[.]_*[a-z].*" c != null) (
            lib.zipListsWith (before: name: "${before}.${name}") parts (lib.tail parts)
          )
        ) words.right
      );
    in
    {
      own = setOf (words.wrong ++ map (w: head (split "[.]" w)) words.right);
      qualified = setOf calls.right;
      others = setOf (map (c: elemAt (split "[.]" c) 2) calls.wrong);
    };

  # Leaves out the imports that nothing else of these items uses.
  withoutImports =
    given: marked:
    let
      words = wordsOf (
        concatStringsSep "\n" (
          map (
            i:
            if i.kind == "import" || i.kind == "comment" then
              ""
            else if keepsBody i || i.kind == "declaration" then
              i.text
            else
              i.reduced
          ) marked
        )
      );
    in
    map (
      i:
      if i.kind == "import" && !uses words given i then
        i
        // {
          # The lines stay, so that what follows is where it was.
          text = lib.concatStrings (builtins.genList (_: "\n") (lines i.text));
          dropped = true;
        }
      else
        i
    ) marked;

  # Whether a module may have an instance that lies neither with its class nor
  # with its type, which only instances for Go types do. Every module above it
  # sees those, whatever it mentions. An alias is no type of the module.
  foreignIn =
    items:
    let
      names =
        regex: texts: filter (n: n != null) (map (t: lib.mapNullable lib.last (match regex t)) texts);
      # The names stand at the beginning. One that did not fit would make the
      # instance foreign, which costs rebuilds only.
      flat = item: replaceStrings [ "\n" ] [ " " ] (substring 0 500 item.text);
      classes = names "class +([A-Za-z0-9_]+).*" (map flat (filter (i: i.kind == "bodies") items));
      types = names "(opaque +)?type +([A-Za-z0-9_]+).*" (
        map flat (filter (i: i.kind == "declaration" && (!has "=" i.text || has "|" i.text)) items)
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
    items:
    let
      step =
        state: item:
        let
          keep = keepsBody item;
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
      positioned = any (i: i.kind == "kept" || i.kind == "bodies" || keepsBody i) items;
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
  parts = partsOf text;
  items = map (i: i // { mentioned = mentionedIn i.text; }) (itemsOf parts);
  inAll = lib.foldl' (
    all: i: lib.mapAttrs (kind: names: names // i.mentioned.${kind}) all
  ) (mentionedIn "") coded;
  coded = filter (i: i.kind != "import" && i.kind != "comment") items;
  strays =
    # The left-out bodies are written with the name of the prelude.
    any (i: i.kind == "import" && has "Prelude" i.line) items
    || match "[ \n]*" (head parts) == null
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
  imports = importsIn text;
  variants = variantsOf items;
  classes = classesOf items;
  foreign = foreignIn items;
  exports = map (i: i.path) (
    importsOf (filter (i: i.kind == "import" && startsWith "export" i.line) items)
  );
  # What importers depend on: the reduced source, the imports it has left, and
  # the generic functions that it is without. Those are in generic, when there
  # are any, with the same for a source that has them. variants gives the
  # variants of the types of a module, and simple says whether every class of a
  # name is simple.
  interface =
    {
      variants,
      simple,
      methods,
    }:
    let
      reduced =
        generics:
        let
          marked = leaveOut { inherit simple methods generics; } items;
          left = withoutImports { inherit variants methods; } marked;
        in
        {
          reduced = render left;
          imports = importsOf (filter (i: !(i.dropped or false)) left);
          without = map (i: i.name) (filter (i: i.out && i.generic or false) marked);
        };
      bare = reduced true;
    in
    if strays then
      {
        reduced = text;
        imports = importsOf items;
        without = [ ];
        generic = null;
      }
    else
      bare // { generic = if bare.without == [ ] then null else reduced false; };
  # What the modules above take of the module's code, or null when there is nothing:
  # its source with these bodies alone, and pieces with the names by which each is
  # called and what it mentions.
  publish =
    {
      variants,
      simple,
      methods,
    }:
    let
      # A constant that is a function is taken like one.
      function =
        i:
        let
          name = match ".*[^A-Za-z0-9_](_*[a-z][A-Za-z0-9_]*)[[:space:]]*" (i.before or "");
        in
        if i.kind == "constant" && name != null && (has "fn(" i.before || has "fn[" i.before) then
          i
          // {
            kind = "kept";
            name = head name;
          }
        else
          i;
      marked = withParts (
        map (
          item:
          let
            i = function item;
          in
          i
          // {
            out =
              (i.kind == "function" || i.kind == "kept" && i.generic or false) && !published i
              ||
                i.kind == "bodies" && i.reduced != null && i.class != null && stringLength i.text > smallInstance;
          }
        ) items
      );
      left = withoutImports { inherit variants methods; } marked;
      pieces = map (i: {
        # Whether handlers and functions are followed into it.
        plain =
          i.kind == "function"
          && !(i.generic or false || has "fn(" i.before || has "fn[" i.before || handles i.before);
        names =
          if i.kind == "bodies" then
            if i.class == null || elem (classOf i) operatorClasses then [ ] else methods (classOf i)
          else
            lib.optional (i.name != null) i.name;
        inherit (i) mentioned;
      }) (filter keepsBody marked);
    in
    if strays then
      {
        reduced = text;
        imports = importsOf items;
        pieces = [
          {
            plain = false;
            names = map (i: i.name) (filter (i: i.name or null != null) items);
            mentioned = inAll;
          }
        ];
      }
    else if lib.all (p: p.names == [ ]) pieces then
      null
    else
      {
        reduced = render left;
        imports = importsOf (filter (i: !(i.dropped or false)) left);
        inherit pieces;
      };
  mentioned = inAll;
  # The modules that are imported, by the names that they have here.
  qualified = lib.listToAttrs (
    filter (i: i.value != null) (
      map (
        i:
        let
          found = importOf i.line;
        in
        {
          name = if found == null then "" else qualifierOf i;
          value = if found != null && found.kind == "kelp" then found.path else null;
        }
      ) (filter (i: i.kind == "import") items)
    )
  );
  # The imports of the module of which a text of it may mention a function;
  # functions gives those that an import of a module brings. They are always written
  # with the module.
  mentions =
    functions: text:
    let
      of =
        item:
        let
          found = importOf item.line;
        in
        found != null
        && found.kind == "kelp"
        && any (n: has "${qualifierOf item}.${n}" text) (functions found.path);
    in
    map (i: (importOf i.line).path) (filter (i: i.kind == "import" && of i) items);
  pureTests = map (t: t.name) (filter (t: t.requires == "Test") tests);
  # The others that may be tests, since a requirement may be an alias that holds
  # Test.
  otherTests = map (t: t.name) (
    filter (
      t:
      !elem t.requires [
        "Test"
        "Bench"
        "Go"
        "Async"
        "Go, Async"
        "Async, Go"
      ]
    ) tests
  );
  hasBenches = any (t: has "Bench" t.requires) tests;
}
