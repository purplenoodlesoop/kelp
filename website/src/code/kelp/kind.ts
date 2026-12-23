/** What a piece of Kelp is. doc/highlighting.md says what each kind means. */
export type Kind =
  | "plain"
  | "keyword"
  | "operator"
  | "punctuation"
  | "comment"
  | "doc"
  | "number"
  | "character"
  | "string"
  | "escape"
  | "interpolation"
  | "external"
  | "type"
  | "typevar"
  | "effect"
  | "class"
  | "module"
  | "variant"
  | "literal"
  | "declaration"
  | "function"
  | "constant"
  | "parameter"
  | "local"
  | "field";

export type Piece = { readonly kind: Kind; readonly start: number; readonly end: number };
