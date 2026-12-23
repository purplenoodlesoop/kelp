const entities: { readonly [key: string]: string } = {
  "&": "&amp;",
  "<": "&lt;",
  ">": "&gt;",
  '"': "&quot;",
};

export const escape = (text: string): string =>
  text.replaceAll(/[&<>"]/gu, (character) => entities[character] ?? character);

const span = (kind: string, text: string): string => `<span class="${kind}">${escape(text)}</span>`;

const tokens =
  /(?<comment>\/\/[^\n]*)|(?<text>"(?:\\.|\$\{[^}]*\}|[^"\\])*")|(?<keyword>\b(?:import|as|go|opaque|type|effect|class|instance|fn|match|if|else|abort)\b)|(?<number>\b\d[\d_.]*\b)|(?<name>\b_*[A-Z][A-Za-z0-9_]*\b)|(?<call>(?<=\b[A-Z][A-Za-z0-9]*\.)[a-z][A-Za-z0-9]*|\b[a-z][A-Za-z0-9]*(?=[([]))|(?<sign>\|>|->|\.\.\.)/gu;

const text = (source: string): string =>
  source
    .split(/(\$\{[^}]*\})/u)
    .map((part) => (part.startsWith("${") ? span("hole", part) : span("str", part)))
    .join("");

const kinds: { readonly [key: string]: string } = {
  comment: "com",
  keyword: "kw",
  number: "num",
  name: "ty",
  call: "call",
  sign: "op",
};

const paint = (groups: { readonly [key: string]: string | undefined }, whole: string): string => {
  if (groups["text"] !== undefined) {
    return text(whole);
  }
  const kind = Object.keys(kinds).find((name) => groups[name] !== undefined);
  return kind === undefined ? escape(whole) : span(kinds[kind] ?? "", whole);
};

export const highlight = (source: string): string => {
  const matches = [...source.matchAll(tokens)];
  const pieces = matches.flatMap((match, index) => {
    const previous = matches[index - 1];
    const from = previous === undefined ? 0 : previous.index + previous[0].length;
    return [escape(source.slice(from, match.index)), paint(match.groups ?? {}, match[0])];
  });
  const last = matches.at(-1);
  const end = last === undefined ? 0 : last.index + last[0].length;
  return pieces.join("") + escape(source.slice(end));
};
