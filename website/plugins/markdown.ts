import { readFileSync } from "node:fs";
import { Marked } from "marked";
import type { Plugin } from "vite";
import { libraries, libraryFiles } from "./libraries.ts";
import { escape, highlight, namesOf } from "../src/code/highlight.ts";
import type { Names } from "../src/code/kelp/names.ts";

type FrontMatter = { readonly [key: string]: string };

const parseFrontMatter = (
  source: string,
): { readonly meta: FrontMatter; readonly body: string } => {
  const match = /^---\n([\s\S]*?)\n---\n/u.exec(source);
  if (match === null || match[1] === undefined) {
    return { meta: {}, body: source };
  }
  const meta = Object.fromEntries(
    match[1]
      .split("\n")
      .map((line) => line.split(/:\s(.*)/u))
      .filter((parts): parts is [string, string, string] => parts.length >= 2)
      .map(([key, value]) => [key.trim(), value.trim()]),
  );
  return { meta, body: source.slice(match[0].length) };
};

const slug = (html: string): string =>
  html
    .replaceAll(/<[^>]*>/gu, "")
    .replaceAll(/&[a-z]+;/gu, "")
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/gu, "-")
    .replaceAll(/^-|-$/gu, "");

const compiled = ["Reading", "Shop"]
  .map((name) => readFileSync(new URL(`../samples/${name}.kelp`, import.meta.url), "utf8"))
  .join("\n");

const checked = (text: string, page: Names): string => {
  if (!compiled.includes(text)) {
    throw new Error(`This Kelp is not in samples/, so nobody compiles it:\n${text}`);
  }
  return highlight(text, page);
};

/** The code of a page is read with the names that the page's own blocks declare. */
const rendered = (body: string): string => {
  const blocks = new Marked({ gfm: true })
    .lexer(body)
    .flatMap((token) => (token.type === "code" && token.lang === "kelp" ? [token] : []));
  const page = namesOf(blocks.map((block): string => String(block.text)));
  return new Marked({
    gfm: true,
    async: false,
    renderer: {
      code: ({ text, lang }) =>
        `<pre class="code-box" tabindex="0"><code>${lang === "kelp" ? checked(text, page) : escape(text)}</code></pre>\n`,
      codespan: ({ text }) => `<code class="code-chip">${highlight(text, page)}</code>`,
    },
  }).parse(body, { async: false });
};

const anchored = (html: string): string =>
  html.replaceAll(
    /<h([23])>([\s\S]*?)<\/h\1>/gu,
    (_, depth: string, inner: string) => `<h${depth} id="${slug(inner)}">${inner}</h${depth}>`,
  );

const framed = (html: string): string =>
  html.replaceAll("<table>", '<div class="table"><table>').replaceAll("</table>", "</table></div>");

export const markdown = (): Plugin => ({
  name: "kelp-markdown",
  enforce: "pre",
  transform(code, id) {
    if (!id.endsWith(".md")) {
      return null;
    }
    for (const file of libraryFiles()) {
      this.addWatchFile(file);
    }
    const { meta, body } = parseFrontMatter(code);
    const html = framed(anchored(rendered(body.replace("<!-- libraries -->", libraries))));
    return {
      code: `export const meta = ${JSON.stringify(meta)};\nexport const html = ${JSON.stringify(html)};`,
      map: null,
    };
  },
});
