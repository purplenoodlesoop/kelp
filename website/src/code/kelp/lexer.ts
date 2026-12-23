import type { Kind, Piece } from "./kind.ts";

/**
 * The tokens of Kelp, as internal/syntax/lexer.go has them. The kind of a keyword, an operator or
 * a bracket is its own spelling. A text with interpolations is a "head", the tokens of the first
 * expression, a "mid" for each further one, and a "tail". A line break is a token only where it
 * ends something.
 */
export type Token = { readonly kind: string; readonly start: number; readonly end: number };

export type Lexed = { readonly tokens: readonly Token[]; readonly comments: readonly Piece[] };

type Hole = { readonly end: number; readonly multi: boolean };

export const keywords: ReadonlySet<string> = new Set([
  "import",
  "as",
  "export",
  "opaque",
  "type",
  "effect",
  "class",
  "instance",
  "fn",
  "match",
  "if",
  "else",
  "abort",
]);

const word = /[A-Za-z_][A-Za-z0-9_]*/uy;
const number =
  /(?:0x[0-9A-Fa-f_]+|0b[01_]+|0o[0-7_]+|[0-9][0-9_]*(?:\.[0-9][0-9_]*)?(?:e-?[0-9][0-9_]*)?)[A-Za-z0-9_]*/uy;
const sign = /\.\.\.|->|\|>|\|\||&&|==|!=|<=|>=|\+\+|[+\-*/%!<>=|()[\]{},.]/uy;
const character = /'(?:\\[^\n]|[^'\\\n])*'/uy;
const escapes = /\\(?:[ntr0"'\\$]|u\{[0-9A-Fa-f]{1,6}\})|\\[^]/gu;

/** A line that ends in one of these goes on in the next line. */
const continuing: ReadonlySet<string> = new Set([
  ",",
  "=",
  "->",
  "(",
  "[",
  "{",
  "|>",
  "||",
  "&&",
  "==",
  "!=",
  "<",
  "<=",
  ">=",
  "++",
  "+",
  "-",
  "*",
  "/",
  "%",
]);

/** A line that begins with one of these goes on from the line before. */
const joining: ReadonlySet<string> = new Set([".", "...", "|>", "|"]);

const openers: { readonly [closer: string]: string } = { ")": "(", "]": "[", "}": "{" };

const matchAt = (pattern: RegExp, source: string, at: number): string | undefined => {
  pattern.lastIndex = at;
  return pattern.exec(source)?.[0];
};

/** The token kind of a word: the first letter after any underscores decides. */
const kindOfWord = (text: string): string => {
  if (text === "_") {
    return "_";
  }
  if (keywords.has(text)) {
    return text;
  }
  return /^_*[A-Z]/u.test(text) ? "upper" : "lower";
};

class Lexer {
  readonly tokens: Token[] = [];
  readonly comments: Piece[] = [];
  readonly #source: string;
  readonly #open: string[] = [];
  readonly #holes: Hole[] = [];
  /** What `#holeEnd` found, so that texts inside texts are not read again and again. */
  readonly #ends = new Map<number, number>();
  #at = 0;
  #last = "";
  #line = -1;

  constructor(source: string) {
    this.#source = source;
  }

  run(): Lexed {
    while (this.#at < this.#source.length) {
      const hole = this.#holes.at(-1);
      if (hole !== undefined && this.#at >= hole.end) {
        this.#holes.pop();
        this.#text(1, hole.multi, false);
      } else {
        this.#next();
      }
    }
    if (this.#line >= 0) {
      this.#emit("eof", 0);
    }
    this.tokens.push({ kind: "eof", start: this.#at, end: this.#at });
    return { tokens: this.tokens, comments: this.comments };
  }

  #next(): void {
    const source = this.#source;
    const at = this.#at;
    const sort = source[at] ?? "";
    if (sort === "\n" || sort === ";") {
      this.#line = this.#line < 0 ? at : this.#line;
      this.#at += 1;
    } else if (source.startsWith("//", at)) {
      this.#comment();
    } else if (sort === '"') {
      const multi = source.startsWith('"""', at);
      this.#text(multi ? 3 : 1, multi, true);
    } else if (sort === "'") {
      this.#maybe("character", matchAt(character, source, at));
    } else if (/[A-Za-z_]/u.test(sort)) {
      const text = matchAt(word, source, at) ?? sort;
      this.#emit(kindOfWord(text), text.length);
    } else if (/[0-9]/u.test(sort)) {
      this.#maybe("number", matchAt(number, source, at));
    } else {
      const text = matchAt(sign, source, at);
      this.#maybe(text ?? "", text);
    }
  }

  #comment(): void {
    const line = this.#source.indexOf("\n", this.#at);
    const text = this.#source.slice(this.#at, line === -1 ? undefined : line);
    const kind = /^\/\/\/(?!\/)/u.test(text) ? "doc" : "comment";
    this.comments.push({ kind, start: this.#at, end: this.#at + text.replace(/\r+$/u, "").length });
    this.#at += text.length;
  }

  /** A token, or one character that is no part of Kelp. */
  #maybe(kind: string, text: string | undefined): void {
    if (text === undefined) {
      this.#at += 1;
    } else {
      this.#emit(kind, text.length);
    }
  }

  /** The piece of a text that begins with `lead` characters of quotes or with the "}" of a hole. */
  #text(lead: number, multi: boolean, first: boolean): void {
    const source = this.#source;
    const quotes = multi ? '"""' : '"';
    let at = this.#at + lead;
    while (at < source.length) {
      if (source[at] === "\n" && !multi) {
        break;
      }
      if (source.startsWith(quotes, at)) {
        this.#emit(first ? "string" : "tail", at + quotes.length - this.#at);
        return;
      }
      const end = source.startsWith("${", at) ? this.#holeEnd(at + 2) : -1;
      if (end >= 0) {
        this.#emit(first ? "head" : "mid", at + 2 - this.#at);
        this.#holes.push({ end, multi });
        return;
      }
      at += source[at] === "\\" && source[at + 1] !== "\n" ? 2 : 1;
    }
    this.#emit(first ? "string" : "tail", Math.min(at, source.length) - this.#at);
  }

  /** Where the "}" of the interpolation stands whose code begins at `from`, or -1. */
  #holeEnd(from: number): number {
    const known = this.#ends.get(from) ?? this.#findHoleEnd(from);
    this.#ends.set(from, known);
    return known;
  }

  #findHoleEnd(from: number): number {
    const source = this.#source;
    let braces = 0;
    let at = from;
    while (at < source.length) {
      const sort = source[at];
      if (sort === "}" && braces === 0) {
        return at;
      }
      if (sort === '"') {
        at = this.#textEnd(at);
        if (at === -1) {
          return -1;
        }
      } else if (sort === "'") {
        at += matchAt(character, source, at)?.length ?? 1;
      } else if (source.startsWith("//", at)) {
        const line = source.indexOf("\n", at);
        at = line === -1 ? source.length : line;
      } else {
        braces += sort === "{" ? 1 : sort === "}" ? -1 : 0;
        at += 1;
      }
    }
    return -1;
  }

  /** The end of the text whose opening quotes stand at `from`, or -1. */
  #textEnd(from: number): number {
    const source = this.#source;
    const quotes = source.startsWith('"""', from) ? '"""' : '"';
    let at = from + quotes.length;
    while (at < source.length) {
      if (source[at] === "\n" && quotes === '"') {
        return -1;
      }
      if (source.startsWith(quotes, at)) {
        return at + quotes.length;
      }
      if (source[at] === "\\" && source[at + 1] !== "\n") {
        at += 2;
      } else if (source.startsWith("${", at)) {
        const end = this.#holeEnd(at + 2);
        at = end === -1 ? at + 2 : end + 1;
      } else {
        at += 1;
      }
    }
    return -1;
  }

  #emit(kind: string, length: number): void {
    if (this.#line >= 0) {
      if (kind !== "mid" && kind !== "tail" && this.#breaks(kind)) {
        this.tokens.push({ kind: "line", start: this.#line, end: this.#line + 1 });
      }
      this.#line = -1;
    }
    if (kind === "eof") {
      return;
    }
    this.tokens.push({ kind, start: this.#at, end: this.#at + length });
    this.#at += length;
    this.#last = kind;
    this.#nest(kind);
  }

  /** Whether the line break before a token of this kind ends something. */
  #breaks(next: string): boolean {
    const open = this.#open.at(-1);
    return (
      this.#last !== "" &&
      !continuing.has(this.#last) &&
      (open === undefined || open === "{") &&
      !joining.has(next)
    );
  }

  #nest(kind: string): void {
    const open = this.#open;
    if (kind === "(" || kind === "[" || kind === "{" || kind === "head") {
      open.push(kind);
      return;
    }
    if (kind === "mid" || kind === "tail") {
      open.length = Math.max(open.lastIndexOf("head"), 0) + (kind === "mid" ? 1 : 0);
      return;
    }
    const opener = openers[kind];
    const at = opener === undefined ? -1 : open.lastIndexOf(opener);
    if (at > open.lastIndexOf("head")) {
      open.length = at;
    }
  }
}

export const lex = (source: string): Lexed => new Lexer(source).run();

/** The pieces of a text or a character: its escapes, and the rest. */
export const textPieces = (
  source: string,
  start: number,
  end: number,
  kind: Kind,
): readonly Piece[] => {
  const found = [...source.slice(start, end).matchAll(escapes)]
    .filter((match) => match[0].length > 2 || /[ntr0"'\\$]/u.test(match[0][1] ?? ""))
    .map((match) => ({ from: start + match.index, to: start + match.index + match[0].length }));
  const ends = [start, ...found.map((escape) => escape.to)];
  return [
    ...found.map(({ from, to }): Piece => ({ kind: "escape", start: from, end: to })),
    ...ends.map((from, index): Piece => ({ kind, start: from, end: found[index]?.from ?? end })),
  ].toSorted((left, right) => left.start - right.start);
};
