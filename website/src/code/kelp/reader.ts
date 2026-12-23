import type { Kind } from "./kind.ts";
import { keywords, type Token } from "./lexer.ts";
import { type Names, sure } from "./names.ts";

type Scope = Map<string, Kind>;

/** How a name stands in an expression: alone, called, or building a value from fields. */
type Use = "bare" | "called" | "built";

const binary: ReadonlySet<string> = new Set([
  "|>",
  "||",
  "&&",
  "==",
  "!=",
  "<",
  "<=",
  ">",
  ">=",
  "++",
  "+",
  "-",
  "*",
  "/",
  "%",
]);

const closers: { readonly [opener: string]: string } = { "(": ")", "[": "]", "{": "}" };
const literals: ReadonlySet<string> = new Set(["number", "string", "character"]);
const inTypeArguments: ReadonlySet<string> = new Set(["upper", "lower", ".", ",", "string", "fn"]);
const inArmHeads: ReadonlySet<string> = new Set([
  "upper",
  "lower",
  "_",
  ".",
  "-",
  "|",
  "as",
  ...literals,
]);
/** Types that no value is written like, so `log(String)` is a signature and no call. */
const builtIn =
  /^(?:U?Int(?:8|16|32|64)?|Float(?:32)?|Byte|Bool|Char|String|Never|Array|Option|Result)$/u;

/** The index of the token that closes each bracket and each text with interpolations, or -1. */
const matchBrackets = (tokens: readonly Token[]): readonly number[] => {
  const close = tokens.map(() => -1);
  const open: number[] = [];
  for (const [index, { kind }] of tokens.entries()) {
    if (kind in closers || kind === "head") {
      open.push(index);
    } else if (kind === "tail" || kind === ")" || kind === "]" || kind === "}") {
      const from = open.findLastIndex((at) => {
        const opener = tokens[at]?.kind ?? "";
        return opener === "head" ? kind === "tail" : closers[opener] === kind;
      });
      const limit = open.findLastIndex((at) => tokens[at]?.kind === "head");
      if (from !== -1 && from >= limit) {
        close[open[from] ?? 0] = index;
        open.length = from;
      }
    }
  }
  return close;
};

/**
 * Reads Kelp by its grammar and says what each name is. It never fails: what it cannot read it
 * steps over, so it takes pieces too - a signature, some arms, an expression, steps with a line
 * `...` between them. What a piece could be only by its surroundings is guessed.
 */
export class Reader {
  readonly kinds: (Kind | undefined)[];
  readonly #source: string;
  readonly #tokens: readonly Token[];
  readonly #close: readonly number[];
  readonly #names: Names;
  #scopes: Scope[] = [];
  #at = 0;
  /** Inside a list in braces, where line breaks mean nothing. */
  #loose = false;
  /** The "->" that ends the guard being read, and so begins no lambda. */
  #arrow = -1;
  /** The piece has steps outside a function, so its `Type name = value` are steps too. */
  #steps = false;
  /** The piece has arms outside a match, so `(a, b) -> value` is one too. */
  #arms = false;

  /** What the reader learns of names goes into `names`. */
  constructor(source: string, tokens: readonly Token[], names: Names) {
    this.#names = names;
    this.#source = source;
    this.#tokens = tokens;
    this.#close = matchBrackets(tokens);
    this.kinds = tokens.map(() => undefined);
  }

  /** The kind of every token. The second reading knows the names that the first one met. */
  read(): readonly Kind[] {
    for (const _ of [1, 2]) {
      this.#at = 0;
      this.#scopes = [new Map()];
      while (this.#kind() !== "eof") {
        const from = this.#at;
        this.#item();
        if (this.#at === from) {
          this.#at += 1;
        }
      }
    }
    return this.#tokens.map((_, index) => this.kinds[index] ?? this.#unread(index));
  }

  // Tokens

  /** The index of the token at or after `index` that counts here. */
  #from(index: number): number {
    let at = index;
    while (this.#loose && this.#tokens[at]?.kind === "line") {
      at += 1;
    }
    return at;
  }

  #kindAt(index: number): string {
    return this.#tokens[this.#from(index)]?.kind ?? "eof";
  }

  #kind(ahead = 0): string {
    this.#at = this.#from(this.#at);
    return this.#kindAt(this.#at + ahead);
  }

  #text(index: number): string {
    const token = this.#tokens[this.#from(index)];
    return token === undefined ? "" : this.#source.slice(token.start, token.end);
  }

  #closeOf(index: number): number {
    return this.#close[this.#from(index)] ?? -1;
  }

  /** Steps over a token, as `kind` when that is not what its spelling says. */
  #take(kind?: Kind): string {
    this.#at = this.#from(this.#at);
    const text = this.#text(this.#at);
    if (kind !== undefined) {
      this.kinds[this.#at] = kind;
    }
    this.#at = Math.min(this.#at + 1, this.#tokens.length - 1);
    return text;
  }

  #got(kind: string): boolean {
    const here = this.#kind() === kind;
    if (here) {
      this.#take();
    }
    return here;
  }

  /** Reads "( item, item )", or as much of it as there is. */
  #list(item: () => void): void {
    const closer = closers[this.#kind()] ?? ">";
    const loose = this.#loose;
    this.#take();
    this.#loose = closer === "}" || loose;
    while (this.#kind() !== closer && !this.#closes()) {
      const from = this.#at;
      if (!this.#got(",")) {
        item();
      }
      if (this.#at === from) {
        this.#take();
      }
    }
    this.#got(closer);
    this.#loose = loose;
  }

  #closes(): boolean {
    return ["eof", ")", "]", "}", "mid", "tail"].includes(this.#kind());
  }

  #unread(index: number): Kind {
    const { kind } = this.#tokens[index] ?? { kind: "eof" };
    if (keywords.has(kind)) {
      return "keyword";
    }
    if (kind === "upper") {
      const next = this.#kindAt(index + 1);
      const text = this.#text(index);
      if (text === "True" || text === "False") {
        return "literal";
      }
      return next === "." ? "module" : next === "(" ? "variant" : this.#names.alone(text);
    }
    if (kind === "lower") {
      return this.#kindAt(index + 1) === "("
        ? "function"
        : this.#kindAt(index - 1) === "."
          ? "field"
          : (this.#names.bare(this.#text(index)) ?? "local");
    }
    if (kind === "number" || kind === "character") {
      return kind;
    }
    if (["string", "head", "mid", "tail"].includes(kind)) {
      return "string";
    }
    if (kind === "line" || kind === "eof") {
      return "plain";
    }
    return /^[()[\]{},._]$/u.test(kind) ? "punctuation" : "operator";
  }

  // Scopes

  #scoped(inside: () => void): void {
    this.#scopes.push(new Map());
    inside();
    this.#scopes.pop();
  }

  #bind(kind: Kind, into: Scope | undefined = this.#scopes.at(-1)): void {
    if (this.#kind() === "_") {
      this.#take();
    } else {
      into?.set(this.#take(kind), kind);
    }
  }

  #lookup(name: string, use: Use): Kind {
    const known =
      this.#scopes.findLast((scope) => scope.has(name))?.get(name) ?? this.#names.bare(name);
    if (known !== undefined) {
      return known;
    }
    if (use === "bare") {
      return "local";
    }
    this.#names.call(name);
    return "function";
  }

  // Looking ahead: the index after something, or -1

  #typeEnd(index: number): number {
    let at = this.#from(index);
    const kind = this.#kindAt(at);
    if (kind === "upper") {
      const qualified = this.#kindAt(at + 1) === "." && this.#kindAt(at + 2) === "upper";
      at = this.#argumentsEnd(qualified ? at + 3 : at + 1);
    } else if (kind === "lower") {
      at = this.#argumentsEnd(at + 1);
    } else if (kind === "(") {
      at = this.#after(at);
    } else if (kind !== "fn") {
      return -1;
    }
    while (at !== -1 && this.#kindAt(at) === "fn") {
      at = this.#from(at) + 1;
      if (this.#kindAt(at) === "[") {
        at = this.#after(at);
      }
      if (at === -1 || this.#kindAt(at) !== "(") {
        return -1;
      }
      at = this.#after(at);
    }
    return at;
  }

  /** The index after the bracket that closes the one at `index`, or -1. */
  #after(index: number): number {
    const close = this.#closeOf(index);
    return close === -1 ? -1 : close + 1;
  }

  /** After the type arguments at `index`: `index` itself if there are none, -1 if "<" compares. */
  #argumentsEnd(index: number): number {
    if (this.#kindAt(index) !== "<") {
      return index;
    }
    let depth = 0;
    let at = this.#from(index);
    while (at !== -1 && at < this.#tokens.length) {
      const kind = this.#tokens[at]?.kind;
      if (kind === "<") {
        depth += 1;
        at += 1;
      } else if (kind === ">") {
        depth -= 1;
        at += 1;
        if (depth === 0) {
          return at;
        }
      } else {
        at = this.#argumentEnd(at);
      }
    }
    return -1;
  }

  /** The index after a token between "<" and ">", or -1 if it cannot stand there. */
  #argumentEnd(at: number): number {
    const kind = this.#tokens[at]?.kind ?? "eof";
    const next = this.#tokens[at + 1]?.kind ?? "eof";
    if (kind === "(" || kind === "[") {
      return this.#after(at);
    }
    const fits =
      inTypeArguments.has(kind) ||
      // The size of `Go.Array<Byte, 32>`, and not a comparison with 32.
      (kind === "number" && next === ">" && [",", "<"].includes(this.#kindAt(at - 1))) ||
      (kind === "line" && (this.#loose || next === ">" || next === ","));
    return fits ? at + 1 : -1;
  }

  /** The index of the name after the type at `index`, or -1. */
  #nameAfterType(index: number): number {
    const end = this.#typeEnd(index);
    return end > 0 && ["lower", "_"].includes(this.#kindAt(end)) ? this.#from(end) : -1;
  }

  /** The index of the name of the function that begins here, or -1. */
  #functionName(): number {
    const opens = (index: number): boolean => ["(", "["].includes(this.#kindAt(index));
    if (this.#kind() === "lower" && opens(this.#at + 1)) {
      return this.#at;
    }
    const name = this.#nameAfterType(this.#at);
    return name > 0 && this.#kindAt(name) === "lower" && opens(name + 1) ? name : -1;
  }

  /** The indexes where the items between the brackets at `open` begin. */
  #items(open: number): readonly number[] {
    const close = this.#closeOf(open);
    const end = close < 0 ? this.#tokens.length - 1 : close;
    const starts = open + 1 < end ? [open + 1] : [];
    let at = open + 1;
    while (at < end) {
      if (this.#tokens[at]?.kind === "," && at + 1 < end) {
        starts.push(at + 1);
      }
      at = Math.max(this.#close[at] ?? -1, at) + 1;
    }
    return starts;
  }

  /** Whether the parentheses at `open` have a `Type name`, or what can only be a type, in them. */
  #typed(open: number): boolean {
    return this.#items(open).some(
      (item) =>
        this.#nameAfterType(item) > 0 ||
        ((builtIn.test(this.#text(item)) || this.#kindAt(item + 1) === "<") &&
          [",", ")"].includes(this.#kindAt(this.#typeEnd(item)))),
    );
  }

  // Declarations, and the pieces that a file cannot have on its own

  #item(): void {
    switch (this.#kind()) {
      case "line":
      case ",":
      case ")":
      case "]":
      case "}":
      case "...": {
        this.#take();
        return;
      }
      case "import":
      case "export": {
        this.#import();
        return;
      }
      case "opaque": {
        this.#take();
        return;
      }
      case "type": {
        this.#type();
        return;
      }
      case "effect":
      case "class": {
        this.#members();
        return;
      }
      case "instance": {
        this.#instance();
        return;
      }
      case "|": {
        this.#take();
        if (this.#kind() === "upper") {
          this.#variant();
        }
        return;
      }
      case "else": {
        if (["->", "lower"].includes(this.#kind(1))) {
          this.#arm();
        } else {
          this.#take();
        }
        return;
      }
      default: {
        this.#loneItem();
      }
    }
  }

  #loneItem(): void {
    if (this.#at === 0 && this.#text(0) === "with" && this.#isWhole(1)) {
      this.#take("keyword");
      return;
    }
    if (!this.#loneWith() && this.#declaration()) {
      return;
    }
    if (this.#armAhead()) {
      this.#arms = true;
      this.#arm();
    } else if (this.#loneRow()) {
      this.#row();
    } else if (this.#loneType()) {
      this.#typeOnItsOwn();
    } else {
      this.#steps = true;
      this.#step();
    }
  }

  /** Whether a step `with` stands here, and no signature that begins with a type variable. */
  #loneWith(): boolean {
    const open = this.#at + 2;
    const signature =
      this.#kindAt(open) === "[" ||
      (this.#kindAt(open) === "(" &&
        (this.#typed(open) || this.#kindAt(this.#after(open)) === "{"));
    return (
      this.#withAhead(this.#assign()) && (this.#kindAt(this.#at + 1) !== "lower" || !signature)
    );
  }

  #declaration(): boolean {
    const name = this.#functionName();
    if (name >= 0) {
      return this.#functionOnItsOwn(name);
    }
    const constant = this.#nameAfterType(this.#at);
    const next = constant < 0 ? "" : this.#kindAt(constant + 1);
    if (this.#kindAt(constant) !== "lower" || !["=", "line", "eof", ","].includes(next)) {
      return false;
    }
    this.#typeExpression();
    const known = next === "," ? "parameter" : this.#steps ? "local" : "constant";
    const text = this.#text(this.#at);
    this.#take(known);
    if (this.#got("=")) {
      this.#scoped(() => {
        this.#expression();
      });
    }
    if (known === "constant") {
      this.#names.declare(text, known);
    } else {
      this.#scopes[0]?.set(text, known);
    }
    return true;
  }

  /** A function, a signature without a body, or a method of an instance; false for a call. */
  #functionOnItsOwn(name: number): boolean {
    if (name === this.#at && this.#kindAt(name + 1) === "(") {
      const items = this.#items(name + 1);
      const body =
        this.#closeOf(name + 1) >= 0 && this.#kindAt(this.#closeOf(name + 1) + 1) === "{";
      const typed = this.#typed(name + 1);
      if (!typed && !body) {
        return false;
      }
      if (!typed && items.length > 0) {
        this.#method();
        return true;
      }
    }
    const text = this.#text(name);
    this.#function();
    this.#names.declare(text, "function");
    return true;
  }

  /** Whether a pattern and "->", or a pattern and its guard, stand here. */
  #armAhead(): boolean {
    const first = this.#at;
    const start = this.#kind();
    if (start === "lower" || start === "_" || start === "->") {
      return false;
    }
    const name = this.#nameAfterType(first);
    if (name > 0 && ["->", "if"].includes(this.#kindAt(name + 1))) {
      return true;
    }
    let at = first;
    while (inArmHeads.has(this.#kindAt(at)) || this.#closeOf(at) >= 0) {
      at = Math.max(this.#closeOf(at), at) + 1;
    }
    const kind = this.#kindAt(at);
    if (at === first || (kind !== "->" && kind !== "if")) {
      return false;
    }
    if (kind === "->" && start === "(" && at === this.#closeOf(first) + 1) {
      /*
       * A lambda takes a product apart in parentheses of its own, so with the name of a field, or
       * with a variant or a literal beside something else, this is an arm.
       */
      const items = this.#items(first);
      const named = items.some(
        (item) => this.#kindAt(item) === "..." || this.#kindAt(item + 1) === "=",
      );
      const fixed = items.some((item) =>
        ["upper", "-", "[", ...literals].includes(this.#kindAt(item)),
      );
      return this.#arms || named || (items.length > 1 && fixed && !this.#typed(first));
    }
    return true;
  }

  /** Whether the whole piece is a list of requirements, `[Orders, Go]`, and no array. */
  #loneRow(): boolean {
    const end = this.#closeOf(this.#at) + 1;
    if (this.#kind() !== "[" || !this.#isWhole(end)) {
      return false;
    }
    const items = this.#items(this.#at);
    const known = (item: number): boolean =>
      ["effect", "class"].includes(this.#names.of(this.#text(item)) ?? "");
    return (
      items.every((item) => [",", "]"].includes(this.#kindAt(this.#typeEnd(item)))) &&
      items.some((item) => this.#kindAt(item) === "upper" && known(item))
    );
  }

  /** Whether the whole piece is a type. */
  #loneType(): boolean {
    const end = this.#typeEnd(this.#at);
    if (end < 0 || !this.#isWhole(end)) {
      return false;
    }
    const kind = this.#kind();
    if (kind === "(" && this.#closeOf(this.#at) + 1 === end) {
      const types = this.#items(this.#at).every(
        (item) =>
          this.#kindAt(item) === "upper" &&
          [",", ")"].includes(this.#kindAt(this.#typeEnd(item))) &&
          !["True", "False"].includes(this.#text(item)) &&
          this.#names.alone(this.#text(item)) !== "variant",
      );
      return this.#typed(this.#at) || (types && end > this.#at + 2);
    }
    return kind !== "lower" || end > this.#at + 1;
  }

  #isWhole(end: number): boolean {
    const rest = this.#kindAt(end) === "line" ? end + 1 : end;
    return this.#at === 0 && this.#kindAt(rest) === "eof";
  }

  #typeOnItsOwn(): void {
    const name = this.#text(this.#at);
    if (this.#kind() !== "upper" || this.#typeEnd(this.#at) !== this.#argumentsEnd(this.#at + 1)) {
      this.#typeExpression();
    } else if (name === "True" || name === "False") {
      this.#take("literal");
    } else {
      // `Fail<String>` is an effect here as it is in brackets.
      this.#take(this.#names.alone(name));
      this.#typeArguments();
    }
  }

  #import(): void {
    this.#got("export");
    this.#got("import");
    if (this.#kind() === "lower" && this.#kind(1) === "string") {
      this.#take("keyword");
      this.#take("external");
      this.#got("as");
      if (this.#kind() === "upper") {
        this.#names.qualify(this.#take("module"), "go");
      }
      return;
    }
    const path: string[] = [];
    while (this.#kind() === "upper") {
      path.push(this.#take("module"));
      if (!this.#got(".")) {
        break;
      }
    }
    const alias = this.#got("as") && this.#kind() === "upper" ? this.#take("module") : path.at(-1);
    this.#names.qualify(alias ?? "", "module");
    if (this.#kind() === "(") {
      this.#list(() => {
        const name = this.#text(this.#at);
        this.#names.import(name, path.join("."));
        this.#take(this.#kind() === "upper" ? (this.#names.of(name) ?? "type") : "function");
      });
    }
  }

  /** `<a, b>` after a declared name. */
  #variables(): void {
    if (this.#kind() === "<") {
      this.kinds[this.#at] = "punctuation";
      this.#list(() => {
        this.#take("typevar");
      });
      this.#closedAngle();
    }
  }

  #closedAngle(): void {
    if (this.#tokens[this.#at - 1]?.kind === ">") {
      this.kinds[this.#at - 1] = "punctuation";
    }
  }

  #type(): void {
    this.#take();
    const at = this.#at;
    const name = this.#take("type");
    this.#names.declare(name, "type");
    this.#variables();
    if (this.#kind() === "(") {
      this.#fields();
    }
    if (!this.#got("=")) {
      return;
    }
    if (this.#kind() === "[") {
      this.kinds[at] = "effect";
      this.#names.declare(name, "effect");
      this.#row("effect");
    } else if (
      this.#kind() === "|" ||
      (this.#kind() === "upper" && ["(", "|"].includes(this.#kind(1)))
    ) {
      this.#got("|");
      while (this.#kind() === "upper") {
        this.#variant();
        if (!this.#got("|")) {
          break;
        }
      }
    } else {
      this.#typeExpression();
    }
  }

  #variant(): void {
    this.#names.declare(this.#text(this.#at), "variant");
    this.#take("variant");
    if (this.#kind() === "(") {
      this.#fields();
    }
  }

  /** `(Type name as "external", ...)`; also the parts of a tuple, which have no names. */
  #fields(): void {
    this.#list(() => {
      this.#typeExpression();
      if (["upper", "lower"].includes(this.#kind())) {
        this.#take("field");
      }
      if (this.#got("as") && this.#kind() === "string") {
        this.#take("external");
      }
    });
  }

  /** An effect with its operations, or a class with its methods. */
  #members(): void {
    const kind = this.#take() === "effect" ? "effect" : "class";
    if (this.#kind() === "upper") {
      this.#names.declare(this.#text(this.#at), kind);
      this.#take(kind);
    }
    this.#variables();
    if (this.#kind() === "[") {
      this.#row("class");
    }
    if (this.#kind() === "{") {
      this.#list(() => {
        if (this.#functionName() >= 0) {
          this.#function();
        }
      });
    }
  }

  #instance(): void {
    this.#take();
    if (this.#kind(1) === ".") {
      this.#take("module");
      this.#take();
    }
    if (this.#kind() === "upper") {
      this.#names.see(this.#text(this.#at), "class", sure.certain);
      this.#take("class");
    }
    this.#typeArguments();
    if (this.#kind() === "[") {
      this.#row("class");
    }
    if (this.#kind() === "{") {
      this.#list(() => {
        if (this.#kind() === "lower") {
          this.#method();
        }
      });
    }
  }

  /** `name(a, b) { ... }` in an instance. */
  #method(): void {
    this.#take("declaration");
    this.#scoped(() => {
      if (this.#kind() === "(") {
        this.#list(() => {
          if (["lower", "_"].includes(this.#kind())) {
            this.#bind("parameter");
          }
        });
      }
      if (this.#kind() === "{") {
        this.#block();
      }
    });
  }

  #function(): void {
    if (this.#functionName() !== this.#at) {
      this.#typeExpression();
    }
    this.#take("declaration");
    if (this.#kind() === "[") {
      this.#row();
    }
    this.#scoped(() => {
      if (this.#kind() === "(") {
        this.#list(() => {
          this.#typeExpression();
          if (["lower", "_"].includes(this.#kind())) {
            this.#bind("parameter");
          }
        });
      }
      if (this.#kind() === "{") {
        this.#block();
      }
    });
  }

  /** Requirements in brackets; `only` where nothing but effects or nothing but classes can stand. */
  #row(only?: "effect" | "class"): void {
    this.#list(() => {
      if (this.#kind() !== "upper") {
        if (this.#kind() === "lower") {
          this.#take("typevar");
        }
        return;
      }
      if (this.#kind(1) === "." && this.#kind(2) === "upper") {
        this.#take("module");
        this.#take();
      }
      const name = this.#text(this.#at);
      if (only !== undefined) {
        this.#names.see(name, only, sure.certain);
      } else if (this.#appliedToVariable(this.#at + 1)) {
        this.#names.see(name, "class", sure.oneVariable);
      } else {
        this.#names.see(name, "effect", sure.otherwise);
      }
      const kind = only ?? this.#names.of(name);
      this.#take(kind === "class" ? kind : "effect");
      this.#typeArguments();
    });
  }

  /** Whether `<a>`, `<f<a>>` or `<Each<f, a>>`, the record of a variable, stands at `index`. */
  #appliedToVariable(index: number): boolean {
    const inner = index + 1;
    if (this.#kindAt(index) !== "<") {
      return false;
    }
    if (this.#text(inner) === "Each" && this.#kindAt(inner + 1) === "<") {
      const end = this.#argumentsEnd(inner + 1);
      const comma = this.#typeEnd(inner + 2);
      return (
        this.#kindAt(comma) === "," &&
        this.#kindAt(comma + 1) === "lower" &&
        this.#typeEnd(comma + 1) === end - 1 &&
        this.#kindAt(end) === ">"
      );
    }
    return this.#kindAt(inner) === "lower" && this.#kindAt(this.#argumentsEnd(inner + 1)) === ">";
  }

  // Types

  #typeExpression(): void {
    const kind = this.#kind();
    if (kind === "upper") {
      if (this.#kind(1) === "." && this.#kind(2) === "upper") {
        this.#take("module");
        this.#take();
      }
      this.#take("type");
      this.#typeArguments();
    } else if (kind === "lower") {
      this.#take("typevar");
      this.#typeArguments();
    } else if (kind === "(") {
      this.#fields();
    }
    while (this.#kind() === "fn") {
      this.#take();
      if (this.#kind() === "[") {
        this.#row("effect");
      }
      if (this.#kind() === "(") {
        this.#list(() => {
          this.#typeExpression();
        });
      }
    }
  }

  #typeArguments(): void {
    if (this.#kind() !== "<") {
      return;
    }
    this.kinds[this.#at] = "punctuation";
    this.#list(() => {
      if (this.#kind() === "[") {
        this.#row("effect");
      } else {
        this.#typeExpression();
      }
    });
    this.#closedAngle();
  }

  // Expressions

  #block(): void {
    const loose = this.#loose;
    this.#take();
    this.#loose = false;
    this.#scoped(() => {
      while (!["}", "eof", "mid", "tail"].includes(this.#kind())) {
        const from = this.#at;
        if (!this.#got("line")) {
          this.#step();
        }
        if (this.#at === from) {
          this.#take();
        }
      }
    });
    this.#got("}");
    this.#loose = loose;
  }

  /** The index of the "=" that makes a step a binding, or -1. */
  #assign(): number {
    // `with Map<String, Int> counts = ...`
    const typed = this.#text(this.#at) === "with" && this.#kindAt(this.#at + 1) === "upper";
    const from = typed ? this.#at + 1 : this.#at;
    let at = Math.max(this.#typeEnd(from), from);
    while (at < this.#tokens.length) {
      const kind = this.#tokens[at]?.kind ?? "eof";
      if (kind === "=") {
        return at;
      }
      const close = this.#close[at] ?? -1;
      if (["eof", "line", ",", ")", "]", "}", "mid", "tail"].includes(kind)) {
        return -1;
      }
      if (close < 0 && (kind in closers || kind === "head")) {
        return -1;
      }
      at = Math.max(close, at) + 1;
    }
    return -1;
  }

  /**
   * Whether a step `with f(x)` or `with name = f(x)` begins here. `with` is no reserved word: it is
   * read so only where something follows that cannot follow a name.
   */
  #withAhead(assign: number): boolean {
    if (this.#text(this.#at) !== "with") {
      return false;
    }
    return assign === -1
      ? ["upper", "lower", "head", "if", "match", "fn", ...literals].includes(this.#kind(1))
      : assign > this.#at + 1;
  }

  #step(): void {
    const assign = this.#assign();
    if (this.#withAhead(assign)) {
      this.#take("keyword");
    }
    if (assign <= this.#at) {
      this.#expression();
      return;
    }
    const bound: Scope = new Map();
    const last = this.#kindAt(assign - 1);
    const typed =
      assign - 1 > this.#at &&
      (last === "lower" || last === "_") &&
      this.#kindAt(assign - 2) !== "as";
    if (typed) {
      this.#typeExpression();
      this.#bind("local", bound);
    } else {
      this.#pattern("local", bound);
    }
    this.#at = assign;
    this.#take();
    const keep = (): void => {
      for (const [name, kind] of bound) {
        this.#scopes.at(-1)?.set(name, kind);
      }
    };
    // Only a function may name itself; anywhere else the name is still what it was outside.
    if (this.#lambdaAhead()) {
      keep();
    }
    this.#expression();
    keep();
  }

  #expression(): void {
    this.#unary(false);
    while (binary.has(this.#kind())) {
      const piped = this.#take() === "|>";
      this.#unary(piped);
    }
  }

  #unary(piped: boolean): void {
    if (this.#kind() === "-" && this.#kind(1) === "number") {
      this.#take("number");
      this.#take();
      this.#postfix(piped, false);
    } else if (this.#kind() === "-" || this.#kind() === "!") {
      this.#take();
      this.#unary(false);
    } else {
      this.#postfix(piped, this.#primary(piped));
    }
  }

  /** Calls and fields after a value; `capital` when that ends with a name such calls can have. */
  #postfix(piped: boolean, capital: boolean): void {
    let upper = capital;
    for (;;) {
      const kind = this.#kind();
      if (kind === "(") {
        this.#arguments();
        upper = false;
      } else if (kind === "<" && upper && this.#use(this.#at, true) !== "bare") {
        this.#typeArguments();
      } else if (kind === "." && ["lower", "upper"].includes(this.#kind(1))) {
        this.#take();
        upper = this.#kind() === "upper";
        const called = this.#use(this.#at + 1, upper) !== "bare";
        const last = ![".", "("].includes(this.#kind(1));
        this.#take(called || (piped && last) ? "function" : "field");
      } else {
        return;
      }
    }
  }

  /** How the name before `index` is used. */
  #use(index: number, upper: boolean): Use {
    if (upper && this.#kindAt(index) === "<") {
      const end = this.#argumentsEnd(index);
      return end > 0 && this.#kindAt(end) === "(" ? this.#use(end, false) : "bare";
    }
    if (this.#kindAt(index) !== "(") {
      return "bare";
    }
    const built = this.#items(this.#from(index)).some(
      (item) =>
        this.#kindAt(item) === "..." ||
        (["lower", "upper"].includes(this.#kindAt(item)) && this.#kindAt(item + 1) === "="),
    );
    return built ? "built" : "called";
  }

  /** The values between brackets, with the names of fields. */
  #arguments(): void {
    this.#list(() => {
      if (this.#got("...")) {
        if (![",", ")", "]"].includes(this.#kind())) {
          this.#expression();
        }
        return;
      }
      if (["lower", "upper"].includes(this.#kind()) && this.#kind(1) === "=") {
        this.#take("field");
        this.#take();
      }
      this.#expression();
    });
  }

  #lambdaAhead(): boolean {
    const close = this.#closeOf(this.#at);
    return (
      this.#kind() === "(" &&
      close > 0 &&
      this.#kindAt(close + 1) === "->" &&
      this.#from(close + 1) !== this.#arrow
    );
  }

  /** Reads one value, and says whether it ends with a capitalized name. */
  #primary(piped: boolean): boolean {
    switch (this.#kind()) {
      case "upper":
      case "lower": {
        return this.#name(piped);
      }
      case "(": {
        if (this.#lambdaAhead()) {
          this.#lambda();
        } else {
          this.#arguments();
        }
        return false;
      }
      case "[": {
        this.#arguments();
        return false;
      }
      case "{": {
        this.#block();
        return false;
      }
      case "head": {
        this.#interpolated();
        return false;
      }
      case "if": {
        this.#if();
        return false;
      }
      case "match": {
        this.#match();
        return false;
      }
      case "abort": {
        this.#take();
        this.#expression();
        return false;
      }
      case "number":
      case "character":
      case "string":
      case "...":
      case "_": {
        this.#take();
        return false;
      }
      default: {
        return false;
      }
    }
  }

  #interpolated(): void {
    const loose = this.#loose;
    this.#loose = false;
    this.#take();
    while (!["tail", "eof"].includes(this.#kind())) {
      const from = this.#at;
      if (!this.#got("mid")) {
        this.#expression();
      }
      if (this.#at === from) {
        this.#take();
      }
    }
    this.#got("tail");
    this.#loose = loose;
  }

  #name(piped: boolean): boolean {
    const at = this.#at;
    const text = this.#text(at);
    const how = (index: number, upper: boolean): Use => {
      const use = this.#use(index, upper);
      const last = !["(", "."].includes(this.#kindAt(index));
      return piped && last ? "called" : use;
    };
    if (this.#kind() === "lower") {
      this.#take(this.#lookup(text, how(at + 1, false)));
      return false;
    }
    if (this.#kind(1) !== "." || !["upper", "lower"].includes(this.#kind(2))) {
      this.#take(text === "True" || text === "False" ? "literal" : "variant");
      return true;
    }
    const member = this.#text(at + 2);
    if (this.#kind(2) === "lower") {
      this.#take(this.#names.qualifier(text, member));
      this.#take();
      this.#take("function");
      return false;
    }
    this.#take("module");
    this.#take();
    const go = this.#names.isGo(text);
    if (!go && this.#kind(1) === "." && this.#kind(2) === "lower") {
      // Repo.Users.find: an effect or a class of a module, and its member.
      this.#take(this.#names.of(member) === "class" ? "class" : "effect");
      this.#take();
      this.#take("function");
      return false;
    }
    const use = how(this.#at + 1, true);
    // A piece may lack the import, and then such a name is Go's more often than not.
    const foreign = go || (!this.#names.isModule(text) && text !== "Prelude");
    this.#take(
      !foreign || use === "built" ? "variant" : use === "called" ? "function" : "constant",
    );
    return true;
  }

  #lambda(): void {
    this.#scoped(() => {
      this.#list(() => {
        if (this.#nameAfterType(this.#at) > 0) {
          this.#typeExpression();
          this.#bind("parameter");
        } else {
          this.#pattern("parameter");
        }
      });
      this.#take();
      this.#expression();
    });
  }

  #if(): void {
    this.#take();
    this.#expression();
    if (this.#kind() === "{") {
      this.#block();
    }
    if (this.#got("else")) {
      if (this.#kind() === "if") {
        this.#if();
      } else if (this.#kind() === "{") {
        this.#block();
      }
    }
  }

  #match(): void {
    this.#take();
    this.#expression();
    if (this.#kind() === "{") {
      this.#list(() => {
        this.#arm();
      });
    }
  }

  // Arms and patterns

  #arm(): void {
    this.#scoped(() => {
      if (this.#got("else")) {
        if (["lower", "_"].includes(this.#kind())) {
          this.#bind("local");
        }
      } else if (!this.#operation()) {
        this.#pattern("local");
      }
      if (this.#kind() === "if") {
        this.#guard();
      }
      if (this.#got("->")) {
        this.#expression();
      }
    });
  }

  #guard(): void {
    const outer = this.#arrow;
    let at = this.#at;
    while (!["->", "eof", ")", "]", "}", "mid", "tail"].includes(this.#kindAt(at))) {
      at = Math.max(this.#closeOf(at), this.#from(at)) + 1;
    }
    this.#arrow = this.#from(at);
    this.#take();
    this.#expression();
    this.#arrow = outer;
  }

  /** `Effect.operation(...)` at the head of an arm. */
  #operation(): boolean {
    if (this.#kind() !== "upper" || this.#kind(1) !== ".") {
      return false;
    }
    if (this.#kind(2) === "upper" && this.#kind(3) === "." && this.#kind(4) === "lower") {
      this.#take("module");
      this.#take();
    }
    if (this.#kind(2) !== "lower") {
      return false;
    }
    this.#names.see(this.#text(this.#at), "effect", sure.certain);
    this.#take("effect");
    this.#take();
    this.#take("function");
    if (this.#kind() === "(") {
      this.#list(() => {
        this.#pattern("parameter");
      });
    }
    return true;
  }

  /** A pattern; the names it binds are of this kind, and go into the innermost scope or `into`. */
  #pattern(kind: Kind, into?: Scope): void {
    do {
      this.#onePattern(kind, into);
      while (this.#got("as")) {
        if (this.#kind() === "lower") {
          this.#bind(kind, into);
        }
      }
    } while (this.#got("|"));
  }

  #onePattern(kind: Kind, into?: Scope): void {
    const here = this.#kind();
    if (["upper", "(", "fn"].includes(here) && this.#nameAfterType(this.#at) > 0) {
      this.#typeExpression();
      this.#bind(kind, into);
    } else if (here === "lower" || here === "_") {
      this.#bind(kind, into);
    } else if (here === "-" && this.#kind(1) === "number") {
      this.#take("number");
      this.#take();
    } else if (here === "upper") {
      this.#variantPattern(kind, into);
    } else if (here === "(" || here === "[") {
      this.#parts(kind, into);
    } else if (literals.has(here)) {
      this.#take();
    }
  }

  #variantPattern(kind: Kind, into?: Scope): void {
    const text = this.#text(this.#at);
    if (this.#kind(1) === "." && this.#kind(2) === "upper") {
      this.#take("module");
      this.#take();
      this.#take("variant");
    } else {
      this.#take(text === "True" || text === "False" ? "literal" : "variant");
    }
    if (this.#kind() === "(") {
      this.#parts(kind, into);
    }
  }

  /** The parts of a product or an array, with the names of fields and "..." for the rest. */
  #parts(kind: Kind, into?: Scope): void {
    this.#list(() => {
      if (this.#got("...")) {
        if (this.#kind() === "lower") {
          this.#bind(kind, into);
        }
        return;
      }
      if (["lower", "upper"].includes(this.#kind()) && this.#kind(1) === "=") {
        this.#take("field");
        this.#take();
      }
      this.#pattern(kind, into);
    });
  }
}
