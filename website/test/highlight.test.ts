import { deepEqual, equal, ok } from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { env } from "node:process";
import { test } from "node:test";
import { highlight, namesOf, pieces } from "../src/code/highlight.ts";

/*
 * `go test ./internal/highlight -update` writes the fixtures with what the compiler says;
 * doc/highlighting.md says what they are and which exceptions there are.
 */

type Sample = { readonly what: string; readonly from: string; readonly runs: readonly string[] };

type Run = { readonly kind: string; readonly text: string };

const read = (path: string): string => readFileSync(new URL(path, import.meta.url), "utf8");

const isSample = (value: unknown): value is Sample =>
  typeof value === "object" &&
  value !== null &&
  "what" in value &&
  "runs" in value &&
  Array.isArray(value.runs);

const samples = readFileSync(
  env["KELP_SAMPLES"] ?? new URL("samples.jsonl", import.meta.url),
  "utf8",
)
  .trimEnd()
  .split("\n")
  .map((line): unknown => JSON.parse(line))
  .filter(isSample);

/** The kind of every character. */
const spread = (runs: readonly Run[]): readonly string[] =>
  runs.flatMap(({ kind, text }) => Array.from({ length: text.length }, () => kind));

/** The pieces with the plain text between them, neighbours of one kind as one. */
const runsOf = (source: string): readonly Run[] => {
  const kinds = Array.from({ length: source.length }, () => "");
  for (const piece of pieces(source)) {
    kinds.fill(piece.kind === "plain" ? "" : piece.kind, piece.start, piece.end);
  }
  const starts = kinds.flatMap((kind, at) => (at === 0 || kinds[at - 1] !== kind ? [at] : []));
  return starts.map((start, index) => ({
    kind: kinds[start] ?? "",
    text: source.slice(start, starts[index + 1]),
  }));
};

const said = (sample: Sample): readonly Run[] =>
  sample.runs.flatMap((kind, index) =>
    index % 2 === 0 ? [{ kind, text: sample.runs[index + 1] ?? "" }] : [],
  );

const textOf = (sample: Sample): string =>
  said(sample)
    .map((run) => run.text)
    .join("");

/** What a name is in its file, and what it may be taken for in a piece that cannot tell. */
const untold: { readonly [kind: string]: readonly string[] } = {
  parameter: ["local", "function"],
  local: ["function"],
  constant: ["local"],
  function: ["local"],
  effect: ["module"],
  class: ["module", "effect"],
  module: ["effect", "class"],
  variant: ["constant", "function"],
};

/** A whole signature or member that looks like a call: `noise()`, `save(User)`. */
const looksLikeCall = /^_*[a-z]\w*\((?:[A-Z]\w*)?\)$/u;

/** An arm with nothing but names, or one variant, in parentheses, `(a, b) -> a`, looks like a lambda. */
const looksLikeLambda = /^\((?:[a-z]\w*(?:, [a-z]\w*)*|[A-Z]\w*\([a-z]\w*\))\) ->/u;

type Difference = { readonly name: string; readonly told: string; readonly taken: string };

const differences = (sample: Sample): readonly Difference[] => {
  const runs = said(sample);
  const source = textOf(sample);
  const taken = spread(runsOf(source));
  const told = spread(runs);
  return [...source.matchAll(/\w+|[^]/gu)].flatMap(({ 0: name, index }) => {
    const [one, other] = [told[index] ?? "", taken[index] ?? ""];
    const same = told
      .slice(index, index + name.length)
      .every((kind, at) => kind === taken[index + at]);
    return same ? [] : [{ name, told: one, taken: other }];
  });
};

/** The kinds of a name that stands alone, or with its arguments, without what declares it. */
const alone: ReadonlySet<string> = new Set(["type", "effect", "class"]);

/** `(k, v)` is a type where a function gives it and two values anywhere else. */
const tupleOfNames = /^\(\w+(?:, \w+)+\)$/u;

/** A line that is left out may have bound the name anew. */
const leftOut = (sample: Sample, { told, taken }: Difference): boolean =>
  sample.what.startsWith("elided") && told === "local" && taken === "parameter";

const allowed = (sample: Sample, difference: Difference): boolean =>
  leftOut(sample, difference) ||
  (["requirement", "type"].includes(sample.what) &&
    alone.has(difference.told) &&
    alone.has(difference.taken)) ||
  (sample.what === "type" && tupleOfNames.test(textOf(sample))) ||
  (untold[difference.told]?.includes(difference.taken) ?? false) ||
  (["signature", "member", "declaration"].includes(sample.what) &&
    looksLikeCall.test(textOf(sample))) ||
  (sample.what === "arm" &&
    difference.taken === "parameter" &&
    looksLikeLambda.test(textOf(sample)));

await test("every Kelp file has the kinds that the compiler gives it", () => {
  const lines = read("files.txt").trimEnd().split("\n");
  ok(lines.length > 100);
  const wrong = lines.filter((line) => {
    const [hash, path] = line.split(" ");
    const sum = createHash("sha256");
    for (const run of runsOf(read(`../../${path ?? ""}`))) {
      sum.update(`${run.kind}\0${run.text}\0`);
    }
    return sum.digest("hex").slice(0, 16) !== hash;
  });
  deepEqual(wrong, []);
});

await test("a whole file that is written out has the same pieces", () => {
  const files = samples.filter((sample) => sample.what === "file");
  ok(files.length > 0);
  for (const file of files) {
    const runs = said(file);
    deepEqual(runsOf(textOf(file)), runs, file.from);
  }
});

await test("a piece of a file has the kinds of the whole, unless it cannot tell", () => {
  const cut = samples.filter((sample) => sample.what !== "file");
  const found = cut.map((sample) => ({ sample, wrong: differences(sample) }));
  const bad = found.flatMap(({ sample, wrong }) =>
    wrong
      .filter((difference) => !allowed(sample, difference))
      .map(({ name, told, taken }) => `${sample.from}: ${name} is ${told}, not ${taken}`),
  );
  deepEqual(bad, []);
  ok(found.filter(({ wrong }) => wrong.length === 0).length > cut.length / 2);
});

await test("pieces that only a text has", () => {
  const cases: readonly (readonly [string, string])[] = [
    ["Order", "Order:type"],
    ["Orders", "Orders:type"],
    ["Go", "Go:effect"],
    ["Show", "Show:class"],
    ["None", "None:variant"],
    ["True", "True:literal"],
    ["Option<Order>", "Option:type <:punctuation Order:type >:punctuation"],
    ["Http.Request", "Http:module .:punctuation Request:type"],
    ["Fail<String>", "Fail:effect <:punctuation String:type >:punctuation"],
    ["Show<a>", "Show:class <:punctuation a:typevar >:punctuation"],
    ["Random", "Random:effect"],
    ["with", "with:keyword"],
    ["with(x)", "with:function (:punctuation x:local ):punctuation"],
    ["with open(x)", "with:keyword open:function (:punctuation x:local ):punctuation"],
    [
      "with (a, _) = open()",
      "with:keyword (:punctuation a:local ,:punctuation _):punctuation =:operator open:function ():punctuation",
    ],
    [
      "with folder = File.temporary()",
      "with:keyword folder:local =:operator File:module .:punctuation temporary:function ():punctuation",
    ],
    [
      "with Map<String, Int> m = open()",
      "with:keyword Map:type <:punctuation String:type ,:punctuation Int:type >:punctuation m:local =:operator open:function ():punctuation",
    ],
    ["(Bytes, Error)", "(:punctuation Bytes:type ,:punctuation Error:type ):punctuation"],
    ["fn[Go]()", "fn:keyword [:punctuation Go:effect ]():punctuation"],
    ["[Orders, Go]", "[:punctuation Orders:effect ,:punctuation Go:effect ]:punctuation"],
    ["[Small, Large]", "[:punctuation Small:variant ,:punctuation Large:variant ]:punctuation"],
    ["(order) -> ...", "(:punctuation order:parameter ):punctuation ->:operator ...:operator"],
    ["_ = ...", "_:punctuation =:operator ...:operator"],
    ["Int limit = 3", "Int:type limit:constant =:operator 3:number"],
    [
      "User admin = find(1)\nsave(admin)",
      "User:type admin:local =:operator find:function (:punctuation 1:number ):punctuation save:function (:punctuation admin:local ):punctuation",
    ],
    [
      "| Rect(Float width)",
      "|:operator Rect:variant (:punctuation Float:type width:field ):punctuation",
    ],
    ["} else { None }", "}:punctuation else:keyword {:punctuation None:variant }:punctuation"],
    [
      "Int double(Int number) {",
      "Int:type double:declaration (:punctuation Int:type number:parameter ) {:punctuation",
    ],
  ];
  for (const [source, want] of cases) {
    const got = runsOf(source)
      .filter((run) => run.kind !== "")
      .map((run) => `${run.text}:${run.kind}`)
      .join(" ");
    equal(got.replaceAll("):punctuation {:punctuation", ") {:punctuation"), want, source);
  }
});

await test("a piece among others knows what they declare", () => {
  const around = namesOf([
    "effect Orders {\n  save(Order order)\n}",
    'import go "strings" as Strings\n\ntype Size = Small | Large',
    "Int price(Order order) { rounded(order) }\n\nclass Priced<a> { Int cost(a item) }",
  ]);
  const cases: readonly (readonly [string, string])[] = [
    ["Orders", "effect"],
    ["Orders.save", "effect punctuation function"],
    ["Small", "variant"],
    ["Priced", "class"],
    ["price", "function"],
    ["rounded", "function"],
    ["Order", "type"],
    ["Strings.Builder", "module punctuation type"],
    ["type Orders(Int count)", "keyword type punctuation type field punctuation"],
    ["(price) -> price", "punctuation parameter punctuation operator parameter"],
  ];
  for (const [source, want] of cases) {
    const got = pieces(source, around).map((piece) => piece.kind);
    equal(got.join(" "), want, source);
  }
  equal(pieces("Orders")[0]?.kind, "type");
});

await test("any text is read to its end, and keeps every character", () => {
  const file = samples.find((sample) => sample.what === "file");
  const source = file === undefined ? "" : textOf(file);
  const cuts = Array.from({ length: 200 }, (_, index) => index * 37);
  const odd = [
    "",
    "'",
    '"${',
    '"${"'.repeat(200),
    "((((",
    "}}}}",
    "a b c : ; # `",
    "type",
    "import",
    "é ∀ 😀",
  ];
  for (const text of [...odd, ...cuts.map((from) => source.slice(from, from * 2 + 5))]) {
    const plain = highlight(text)
      .replaceAll(/<\/?span[^>]*>/gu, "")
      .replaceAll("&lt;", "<")
      .replaceAll("&gt;", ">")
      .replaceAll("&quot;", '"')
      .replaceAll("&amp;", "&");
    equal(plain, text);
  }
});
