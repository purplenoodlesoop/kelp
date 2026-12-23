import { globalStyle } from "@vanilla-extract/css";
import type { Kind } from "../code/kelp/kind.ts";
import { night, sea, vars } from "./theme.css.ts";

globalStyle(":root", {
  colorScheme: "light dark",
  "@media": {
    [night]: {
      vars: {
        [vars.colour.page]: "#06222d",
        [vars.colour.raised]: "#0b303c",
        [vars.colour.ink]: "#e3f1e8",
        [vars.colour.quiet]: "#9dbfb8",
        [vars.colour.line]: "#1c4a55",
        [vars.colour.link]: "#7fccbd",
        [vars.colour.gives]: "#7fccbd",
        [vars.colour.needs]: "#ff9d78",
        [vars.colour.takes]: "#f0c95a",
        [vars.colour.code]: "#041822",
      },
    },
  },
});

globalStyle("*, *::before, *::after", { boxSizing: "border-box" });

globalStyle("body", {
  margin: 0,
  background: vars.colour.page,
  color: vars.colour.ink,
  fontFamily: vars.font.text,
  fontSize: "1.0625rem",
  lineHeight: 1.6,
  textRendering: "optimizeLegibility",
});

globalStyle("h1, h2, h3", {
  margin: 0,
  fontWeight: 750,
  letterSpacing: "-0.022em",
  lineHeight: 1.1,
  textWrap: "balance",
});

globalStyle("p", { margin: 0, textWrap: "pretty" });
globalStyle("a", { color: vars.colour.link, textUnderlineOffset: "0.2em" });
globalStyle(":focus-visible", { outline: `3px solid ${sea.gold}`, outlineOffset: "3px" });
globalStyle("::selection", { background: sea.gold, color: sea.ink });

/** The colours of Kelp on the dark ground of a code box, as doc/highlighting.md recommends them. */
const code: { readonly [kind in Exclude<Kind, "plain">]: string } = {
  keyword: "#a9b8f5",
  operator: "#8fb3ad",
  punctuation: "#7d9f9b",
  comment: "#7a9c97",
  doc: "#9dbfb0",
  number: "#f3c6a5",
  character: "#b9e4a0",
  string: "#b9e4a0",
  escape: "#e8f2a0",
  interpolation: "#f2fff8",
  external: "#9fd6b0",
  type: "#7fccbd",
  typevar: "#b5ded6",
  effect: "#ff9d78",
  class: "#8cc4ee",
  module: "#9ab6c6",
  variant: "#eeb0d4",
  literal: "#f3c6a5",
  declaration: "#f0c95a",
  function: "#f0c95a",
  constant: "#f3c6a5",
  parameter: "#efe3c8",
  local: "#d6e8df",
  field: "#c2d8ea",
};

for (const [kind, color] of Object.entries(code)) {
  globalStyle(`code .${kind}`, { color });
}

globalStyle("code .effect, code .declaration", { fontWeight: 650 });
globalStyle("code .typevar", { fontStyle: "italic" });

globalStyle("code", {
  fontFamily: vars.font.code,
  fontWeight: 450,
  fontFeatureSettings: '"calt" 0',
});

globalStyle(".code-box", {
  margin: 0,
  padding: "1.1rem 1.25rem",
  overflowX: "auto",
  background: vars.colour.code,
  color: vars.colour.codeText,
  fontSize: "0.8125rem",
  lineHeight: 1.75,
  tabSize: 2,
});

globalStyle(".code-chip", {
  padding: "0.16em 0.45em",
  background: vars.colour.code,
  color: vars.colour.codeText,
  fontSize: "0.84em",
  boxDecorationBreak: "clone",
  WebkitBoxDecorationBreak: "clone",
});
