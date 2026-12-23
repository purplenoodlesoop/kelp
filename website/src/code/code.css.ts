import { globalStyle, style } from "@vanilla-extract/css";
import { vars } from "../app/theme.css.ts";

export const code = style({
  margin: 0,
  padding: "1.1rem 1.25rem",
  overflowX: "auto",
  background: vars.colour.code,
  color: vars.colour.codeText,
  fontFamily: vars.font.code,
  fontSize: "0.8125rem",
  lineHeight: 1.75,
  fontVariationSettings: '"wdth" 75',
  tabSize: 2,
});

globalStyle(`${code} code`, { fontFamily: "inherit" });
