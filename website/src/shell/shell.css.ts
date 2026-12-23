import { style } from "@vanilla-extract/css";
import { sea } from "../app/theme.css.ts";

export const header = style({
  position: "sticky",
  top: 0,
  zIndex: 2,
  display: "flex",
  alignItems: "center",
  justifyContent: "space-between",
  gap: "1rem",
  minHeight: "3.75rem",
  paddingInline: "clamp(1rem, 6vw, 6rem)",
  background: sea.deep,
  color: sea.foam,
});

export const home = style({
  display: "inline-flex",
  alignItems: "center",
  gap: "0.5rem",
  color: "inherit",
  fontWeight: 750,
  fontSize: "1.5rem",
  lineHeight: 1,
  textDecoration: "none",
});

export const mark = style({ width: "1.75rem", height: "1.75rem" });

export const nav = style({ display: "flex", gap: "clamp(0.9rem, 3vw, 1.75rem)" });

export const link = style({
  color: "inherit",
  fontWeight: 600,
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
