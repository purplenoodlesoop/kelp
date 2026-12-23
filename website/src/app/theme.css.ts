import { createGlobalTheme } from "@vanilla-extract/css";

export const night = "(prefers-color-scheme: dark)";

export const sea = {
  sunlit: "#a8e0cd",
  shallow: "#54b0a8",
  mid: "#155a64",
  deep: "#06222d",
  foam: "#eef6ef",
  ink: "#06242c",
  gold: "#dca935",
} as const;

export const vars = createGlobalTheme(":root", {
  colour: {
    page: "#eef6ef",
    raised: "#fbfdf9",
    ink: "#06242c",
    quiet: "#3c5e63",
    line: "#c3d8cf",
    link: "#0b5f69",
    gives: "#0b6b73",
    needs: "#b03a1a",
    takes: "#7a5a0a",
    code: "#06222d",
    codeText: "#d6e8df",
  },
  font: {
    pixel: '"Pixelify Sans Variable", monospace',
    text: '"Atkinson Hyperlegible Next Variable", system-ui, sans-serif',
    code: '"Martian Mono Variable", ui-monospace, monospace',
  },
});
