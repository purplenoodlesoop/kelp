import type { Kind, Piece } from "./kelp/kind.ts";
import { lex, textPieces, type Token } from "./kelp/lexer.ts";
import { Names } from "./kelp/names.ts";
import { Reader } from "./kelp/reader.ts";

const entities: { readonly [key: string]: string } = {
  "&": "&amp;",
  "<": "&lt;",
  ">": "&gt;",
  '"': "&quot;",
};

export const escape = (text: string): string =>
  text.replaceAll(/[&<>"]/gu, (character) => entities[character] ?? character);

const tokenPieces = (source: string, token: Token, kind: Kind): readonly Piece[] => {
  const { start, end } = token;
  if (kind === "character") {
    return textPieces(source, start, end, kind);
  }
  if (kind !== "string") {
    return kind === "plain" ? [] : [{ kind, start, end }];
  }
  const from = token.kind === "mid" || token.kind === "tail" ? start + 1 : start;
  const to = token.kind === "head" || token.kind === "mid" ? end - 2 : end;
  return [
    { kind: "interpolation", start, end: from },
    ...textPieces(source, from, to, kind),
    { kind: "interpolation", start: to, end },
  ];
};

/** The names that these files or pieces of Kelp declare, import and use. */
export const namesOf = (sources: readonly string[]): Names => {
  const names = new Names();
  for (const source of sources) {
    new Reader(source, lex(source).tokens, names).read();
  }
  return names;
};

/**
 * What the parts of a file or a piece of Kelp are, in order; what is left out is plain. `around`
 * has the names of the code that the piece stands among.
 */
export const pieces = (source: string, around?: Names): readonly Piece[] => {
  const { tokens, comments } = lex(source);
  const kinds = new Reader(source, tokens, new Names(around)).read();
  return [
    ...comments,
    ...tokens.flatMap((token, index) => tokenPieces(source, token, kinds[index] ?? "plain")),
  ]
    .filter((piece) => piece.start < piece.end)
    .toSorted((left, right) => left.start - right.start);
};

/** Kelp as HTML: each piece in a span whose class is its kind. */
export const highlight = (source: string, around?: Names): string => {
  const found = pieces(source, around);
  const html = found.map(({ kind, start, end }, index) => {
    const before = source.slice(found[index - 1]?.end ?? 0, start);
    return `${escape(before)}<span class="${kind}">${escape(source.slice(start, end))}</span>`;
  });
  return html.join("") + escape(source.slice(found.at(-1)?.end ?? 0));
};
