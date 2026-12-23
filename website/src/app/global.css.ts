import { globalStyle } from "@vanilla-extract/css";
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
  fontFamily: vars.font.pixel,
  fontWeight: 500,
  lineHeight: 1.08,
  textWrap: "balance",
});

globalStyle("p", { margin: 0, textWrap: "pretty" });
globalStyle("a", { color: vars.colour.link, textUnderlineOffset: "0.2em" });
globalStyle(":focus-visible", { outline: `3px solid ${sea.gold}`, outlineOffset: "3px" });
globalStyle("::selection", { background: sea.gold, color: sea.ink });

globalStyle(".kw", { color: "#ff9d78" });
globalStyle(".ty", { color: "#7fccbd" });
globalStyle(".call", { color: "#f0c95a" });
globalStyle(".str", { color: "#b9e4a0" });
globalStyle(".hole", { color: "#ffffff" });
globalStyle(".num", { color: "#ffc7a8" });
globalStyle(".op", { color: "#8fb3ad" });
globalStyle(".com", { color: "#8fb3ad" });
