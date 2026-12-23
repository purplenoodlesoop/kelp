import { style } from "@vanilla-extract/css";
import { sea, vars } from "../app/theme.css.ts";

const bar = style({
  display: "flex",
  alignItems: "center",
  justifyContent: "space-between",
  gap: "1rem",
  padding: "0.9rem clamp(1rem, 4vw, 3rem)",
});

export const header = style([
  bar,
  { background: vars.colour.page, borderBottom: `1px solid ${vars.colour.line}` },
]);

export const floating = style([
  bar,
  { position: "absolute", insetInline: 0, top: 0, zIndex: 2, color: sea.ink },
]);

export const home = style({
  display: "inline-flex",
  alignItems: "center",
  gap: "0.5rem",
  color: "inherit",
  fontFamily: vars.font.pixel,
  fontSize: "1.5rem",
  lineHeight: 1,
  textDecoration: "none",
});

export const mark = style({ width: "1.75rem", height: "1.75rem" });

export const nav = style({ display: "flex", gap: "clamp(0.9rem, 3vw, 1.75rem)" });

export const link = style({
  color: "inherit",
  fontWeight: 550,
  textDecoration: "none",
  whiteSpace: "nowrap",
  selectors: {
    "&:hover, &[aria-current]": { textDecoration: "underline", textDecorationThickness: "2px" },
  },
  "@media": { "(max-width: 26rem)": { fontSize: "0.9375rem" } },
});

export const skip = style({
  position: "absolute",
  insetInlineStart: "1rem",
  top: "-4rem",
  zIndex: 3,
  padding: "0.5rem 1rem",
  background: sea.foam,
  color: sea.ink,
  selectors: { "&:focus": { top: "1rem" } },
});
