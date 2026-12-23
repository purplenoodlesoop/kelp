import { globalStyle, style } from "@vanilla-extract/css";
import { sea, vars } from "../app/theme.css.ts";

const measure = "38rem";

export const top = style({
  position: "relative",
  display: "grid",
  alignItems: "end",
  minHeight: "min(62svh, 30rem)",
  overflow: "hidden",
  background: sea.mid,
});

export const canvas = style({
  position: "absolute",
  inset: 0,
  width: "100%",
  height: "100%",
  imageRendering: "pixelated",
});

export const headline = style({
  position: "relative",
  display: "grid",
  gap: "0.75rem",
  width: `min(100% - 2rem, ${measure})`,
  marginInline: "auto",
  paddingBlock: "3rem 2rem",
  color: sea.foam,
});

export const title = style({
  fontSize: "clamp(2.6rem, 8vw, 4.75rem)",
  textShadow: `4px 4px 0 ${sea.deep}`,
});

export const lead = style({
  justifySelf: "start",
  padding: "0.2rem 0.6rem",
  background: sea.deep,
  fontSize: "1.15rem",
});

export const text = style({
  display: "grid",
  gap: "1.15rem",
  width: `min(100% - 2rem, ${measure})`,
  marginInline: "auto",
  paddingBlock: "3rem 6rem",
  fontSize: "1.125rem",
});

globalStyle(`${text} > *`, { minWidth: 0 });
globalStyle(`${text} > h2`, { marginTop: "2.2rem", fontSize: "clamp(1.8rem, 5vw, 2.35rem)" });
globalStyle(`${text} > h2:first-child`, { marginTop: 0 });

export const anatomy = style({
  display: "grid",
  gap: "1.5rem 2.5rem",
  alignItems: "stretch",
  "@media": { "(min-width: 34rem)": { gridTemplateColumns: "13rem 1fr" } },
});

export const plant = style({ width: "13rem", maxWidth: "100%", height: "auto" });

export const labels = style({
  display: "grid",
  alignContent: "space-between",
  gap: "1.25rem",
  margin: 0,
});

export const label = style({ fontFamily: vars.font.pixel, fontSize: "1.45rem", lineHeight: 1.2 });
export const says = style({ margin: 0 });

export const words = style({ display: "grid", gap: "0.85rem", margin: 0 });

globalStyle(`${words} > div`, {
  display: "grid",
  gap: "0 1.25rem",
  "@media": { "(min-width: 34rem)": { gridTemplateColumns: "15rem 1fr" } },
});

export const phrase = style({
  paddingTop: "0.25rem",
  color: vars.colour.gives,
  fontFamily: vars.font.code,
  fontSize: "0.8125rem",
});

export const next = style({ marginTop: "1rem", fontSize: "1.25rem", fontWeight: 650 });
