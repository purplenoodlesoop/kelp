import { globalStyle, style } from "@vanilla-extract/css";
import { sea, vars } from "../app/theme.css.ts";

const gutter = "clamp(1rem, 6vw, 6rem)";
const wide = "(min-width: 60rem)";

export const dive = style({
  position: "relative",
  background: `linear-gradient(${sea.sunlit}, ${sea.shallow} 18%, ${sea.mid} 50%, ${sea.deep})`,
});

export const canvas = style({
  position: "fixed",
  inset: "3.75rem 0 0",
  width: "100%",
  height: "calc(100% - 3.75rem)",
  imageRendering: "pixelated",
});

const above = style({ position: "relative", marginInline: gutter });

export const hero = style([
  above,
  {
    display: "flex",
    flexDirection: "column",
    justifyContent: "center",
    gap: "1.5rem",
    minHeight: "calc(100svh - 3.75rem)",
    maxWidth: "36rem",
    paddingBlock: "3rem 4rem",
    color: sea.ink,
    "@media": {
      "(max-width: 40rem)": { justifyContent: "flex-start", paddingTop: "3rem" },
    },
  },
]);

export const title = style({ fontSize: "clamp(2.7rem, 6.4vw, 4.75rem)", lineHeight: 1 });

export const lead = style({ maxWidth: "31rem", fontSize: "1.25rem", lineHeight: 1.5 });

export const actions = style({ display: "flex", flexWrap: "wrap", gap: "0.75rem 1rem" });

const button = style({
  display: "inline-block",
  padding: "0.7rem 1.15rem",
  fontWeight: 600,
  textDecoration: "none",
  clipPath:
    "polygon(0 4px, 4px 4px, 4px 0, calc(100% - 4px) 0, calc(100% - 4px) 4px, 100% 4px, 100% calc(100% - 4px), calc(100% - 4px) calc(100% - 4px), calc(100% - 4px) 100%, 4px 100%, 4px calc(100% - 4px), 0 calc(100% - 4px))",
  selectors: { "&:focus-visible": { clipPath: "none" } },
});

export const primary = style([
  button,
  {
    background: sea.ink,
    color: sea.foam,
    selectors: {
      "&:hover": { background: "#0e4450" },
      [`footer &`]: { background: sea.gold, color: sea.ink },
      [`footer &:hover`]: { background: "#f0c95a" },
    },
  },
]);

export const secondary = style([
  button,
  { background: sea.foam, color: sea.ink, selectors: { "&:hover": { background: "#ffffff" } } },
]);

export const onDeep = secondary;

export const panel = style([
  above,
  {
    display: "grid",
    gap: "1.15rem",
    maxWidth: "45rem",
    marginBottom: "clamp(7rem, 34vh, 20rem)",
    padding: "clamp(1.25rem, 3.5vw, 2.25rem)",
    background: vars.colour.page,
    color: vars.colour.ink,
    "@media": { [wide]: { width: "50vw" } },
  },
]);

globalStyle(`${panel} > *, footer > *`, { minWidth: 0 });

export const heading = style({ fontSize: "clamp(1.8rem, 4vw, 2.5rem)" });

export const parts = style({ display: "grid", gap: "0.9rem", margin: 0 });

globalStyle(`${parts} > div`, { display: "grid", gap: "0.3rem" });

export const partTitle = style({
  display: "flex",
  flexWrap: "wrap",
  alignItems: "center",
  gap: "0.35rem 0.75rem",
  fontWeight: 700,
});
export const partText = style({ margin: 0 });

export const refused = style({ whiteSpace: "pre", fontSize: "0.75rem" });

export const speeds = style({ width: "100%", borderCollapse: "collapse", textAlign: "right" });

globalStyle(`${speeds} th, ${speeds} td`, { padding: "0.45rem 0 0.45rem 0.75rem" });
globalStyle(`${speeds} td`, { whiteSpace: "nowrap", fontVariantNumeric: "tabular-nums" });
globalStyle(`${speeds} th:first-child`, { paddingLeft: 0, textAlign: "left" });
globalStyle(`${speeds} tbody th`, { fontWeight: 400 });
globalStyle(`${speeds} td:nth-child(2)`, { fontWeight: 700 });
globalStyle(`${speeds} tbody tr`, { borderTop: "1px solid currentColor" });

export const list = style({ display: "grid", gap: "0.45rem", margin: 0, paddingLeft: "1.1rem" });

export const rock = style([
  above,
  {
    display: "grid",
    alignContent: "end",
    gap: "1.35rem",
    minHeight: "100svh",
    maxWidth: "35rem",
    paddingBottom: "clamp(7rem, 20vh, 11rem)",
    color: sea.foam,
  },
]);

export const bottomTitle = style({ fontSize: "clamp(2.2rem, 5.2vw, 3.6rem)" });
export const bottomText = style({ fontSize: "1.15rem" });
