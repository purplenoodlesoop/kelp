import { existsSync, readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const library = fileURLToPath(new URL("../../lib/", import.meta.url));
const source = "https://github.com/purplenoodlesoop/kelp/blob/main/lib/";

/** What programs may import: the files of lib/, but for what is internal to it. */
export const libraryFiles = (): readonly string[] =>
  readdirSync(library, { recursive: true, encoding: "utf8" })
    .filter((file) => file.endsWith(".kelp") && !file.includes("Internal"))
    .toSorted((a, b) => a.localeCompare(b))
    .map((file) => library + file);

const over = /,? over (?:the [a-z ]+ of )?(?:Go’s )?(`[^`]+`(?: and (?:Go’s )?`[^`]+`)*)/u;

/** The first paragraph of the comment that a module begins with. */
const about = (file: string): string => {
  const lines = readFileSync(file, "utf8").split("\n");
  const end = lines.findIndex((line) => !line.startsWith("/// "));
  const text = lines
    .slice(0, end)
    .map((line) => line.slice(4))
    .join(" ");
  if (text === "") {
    throw new Error(`${file} does not say what it is for`);
  }
  return text.replaceAll("'", "’");
};

const firstSentence = (text: string): string => {
  const [first = ""] = text.replace(over, "").split(/(?<=\.)\s/u);
  return first;
};

/** A version without a name of its own is known by its date: `v0.0.0-20250107143737-35a0c7bd7edc`. */
const shown = (version: string): string =>
  version.replace(/^v0\.0\.0-(\d{4})(\d\d)(\d\d)\d{6}-[0-9a-f]+$/u, "of $1-$2-$3");

/** The Go modules that a wrapper needs, with their versions, or what it says that it is over. */
const wrapped = (file: string, text: string): string => {
  const needs = file.replace(/\.kelp$/u, ".go.mod");
  if (existsSync(needs)) {
    return [...readFileSync(needs, "utf8").matchAll(/^(?:require )?\s*(\S+\.\S+\/\S+) (v\S+)/gmu)]
      .map(
        ([, path = "", version = ""]) =>
          `[${path}](https://pkg.go.dev/${path}@${version}) ${shown(version)}`,
      )
      .join(", ");
  }
  const names = [...(over.exec(text)?.[1] ?? "").matchAll(/`([^`]+)`/gu)];
  return names.length === 0
    ? "Kelp alone"
    : names.map(([, path = ""]) => `[${path}](https://pkg.go.dev/${path})`).join(", ");
};

const row = (file: string): string => {
  const path = file.slice(library.length);
  const name = path.replace(/\.kelp$/u, "").replaceAll("/", ".");
  const text = about(file);
  return `| [${name}](${source}${path}) | ${firstSentence(text).replaceAll("|", String.raw`\|`)}<br>${wrapped(file, text)} |`;
};

/** The wrapper libraries as a table, made from their sources. */
export const libraries = (): string =>
  [
    "| Module | What it is for, and what it is made of |",
    "| --- | --- |",
    ...libraryFiles().map(row),
  ].join("\n");
