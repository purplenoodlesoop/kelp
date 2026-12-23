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
  inset: 0,
  width: "100%",
  height: "100%",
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
    minHeight: "100svh",
    maxWidth: "36rem",
    paddingBlock: "6rem 4rem",
    color: sea.ink,
    "@media": {
      "(max-width: 40rem)": { justifyContent: "flex-start", paddingTop: "7rem" },
    },
  },
]);

export const title = style({ fontSize: "clamp(2.9rem, 7.4vw, 5.25rem)", lineHeight: 0.98 });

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
    maxWidth: "39rem",
    marginBottom: "clamp(7rem, 34vh, 20rem)",
    padding: "clamp(1.25rem, 3.5vw, 2.25rem)",
    background: vars.colour.page,
    color: vars.colour.ink,
    "@media": { [wide]: { width: "47vw" } },
  },
]);

globalStyle(`${panel} > *, footer > *`, { minWidth: 0 });

export const heading = style({ fontSize: "clamp(1.8rem, 4vw, 2.5rem)" });

export const signature = style({
  fontFamily: vars.font.code,
  fontSize: "clamp(0.85rem, 2.3vw, 1.0625rem)",
  lineHeight: 2.1,
  overflowWrap: "anywhere",
});

export const gives = style({ vars: { "--role": vars.colour.gives } });
export const name = style({ vars: { "--role": vars.colour.ink } });
export const needs = style({ vars: { "--role": vars.colour.needs } });
export const takes = style({ vars: { "--role": vars.colour.takes } });

globalStyle(`${signature} > span`, {
  color: "var(--role)",
  fontWeight: 600,
  whiteSpace: "pre-wrap",
  borderBottom: "4px solid var(--role)",
});
globalStyle(`${signature} > ${name}`, { borderBottomColor: "transparent" });

export const parts = style({ display: "grid", gap: "0.9rem", margin: 0 });

globalStyle(`${parts} > div`, {
  display: "grid",
  gap: "0 1.25rem",
  "@media": { "(min-width: 34rem)": { gridTemplateColumns: "9.5rem 1fr" } },
});

export const partTitle = style({ color: "var(--role)", fontWeight: 700 });
export const partText = style({ margin: 0 });

export const columns = style({
  display: "grid",
  gap: "1.25rem 2rem",
  "@media": { "(min-width: 38rem)": { gridTemplateColumns: "1fr 1fr" } },
});

export const small = style({ marginBottom: "0.4rem", fontSize: "1.4rem" });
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
