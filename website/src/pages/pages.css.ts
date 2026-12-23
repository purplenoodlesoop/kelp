import { globalStyle, style } from "@vanilla-extract/css";
import { vars } from "../app/theme.css.ts";

const wide = "(min-width: 56rem)";

export const docsLayout = style({
  display: "grid",
  gap: "2rem 4rem",
  maxWidth: "66rem",
  marginInline: "auto",
  padding: "2rem clamp(1rem, 4vw, 3rem) 6rem",
  "@media": { [wide]: { gridTemplateColumns: "13rem minmax(0, 42rem)", paddingTop: "3.5rem" } },
});

export const docsNav = style({
  "@media": { [wide]: { position: "sticky", top: "2rem", alignSelf: "start" } },
});

export const docsSection = style({
  marginBottom: "0.35rem",
  fontFamily: vars.font.pixel,
  fontSize: "1.3rem",
});

export const docsList = style({
  display: "flex",
  flexWrap: "wrap",
  gap: "0.25rem 1.1rem",
  margin: "0 0 1.25rem",
  padding: 0,
  listStyle: "none",
  "@media": { [wide]: { display: "grid" } },
});

export const docsLink = style({
  display: "inline-block",
  paddingBlock: "0.15rem",
  color: vars.colour.quiet,
  textDecoration: "none",
  selectors: {
    "&:hover": { textDecoration: "underline" },
    '&[aria-current="page"]': {
      color: vars.colour.ink,
      fontWeight: 700,
      boxShadow: `inset 0 -4px 0 ${vars.colour.takes}`,
    },
  },
});

export const docsArticle = style({ minWidth: 0 });

export const prose = style({ display: "grid", gap: "1.1rem" });

globalStyle(`${prose} > *`, { minWidth: 0 });
globalStyle(`${prose} h1`, { marginBottom: "0.3rem", fontSize: "clamp(2.3rem, 6vw, 3.25rem)" });
globalStyle(`${prose} h2`, { marginTop: "1.6rem", fontSize: "1.75rem" });
globalStyle(`${prose} ul, ${prose} ol`, {
  display: "grid",
  gap: "0.4rem",
  margin: 0,
  paddingLeft: "1.25rem",
});
globalStyle(`${prose} pre`, {
  margin: 0,
  padding: "1.1rem 1.25rem",
  overflowX: "auto",
  background: vars.colour.code,
  color: vars.colour.codeText,
  fontSize: "0.8125rem",
  fontVariationSettings: '"wdth" 75',
  lineHeight: 1.75,
});
globalStyle(`${prose} code`, { fontFamily: vars.font.code });
globalStyle(`${prose} :not(pre) > code`, {
  padding: "0.1em 0.35em",
  background: vars.colour.raised,
  fontSize: "0.82em",
  boxShadow: `inset 0 0 0 1px ${vars.colour.line}`,
});
globalStyle(`${prose} .table`, { overflowX: "auto" });
globalStyle(`${prose} table`, { width: "100%", borderCollapse: "collapse" });
globalStyle(`${prose} th, ${prose} td`, {
  padding: "0.6rem 1rem 0.6rem 0",
  borderBottom: `1px solid ${vars.colour.line}`,
  textAlign: "left",
  verticalAlign: "top",
});
globalStyle(`${prose} td:first-child`, { whiteSpace: "nowrap" });

export const pager = style({
  display: "flex",
  flexWrap: "wrap",
  justifyContent: "space-between",
  gap: "1rem",
  marginTop: "3rem",
  paddingTop: "1.25rem",
  borderTop: `1px solid ${vars.colour.line}`,
  fontWeight: 600,
});

export const lost = style({
  display: "grid",
  gap: "1rem",
  maxWidth: "38rem",
  marginInline: "auto",
  padding: "6rem 1rem",
});

export const lostTitle = style({ fontSize: "clamp(2.4rem, 8vw, 4rem)" });
