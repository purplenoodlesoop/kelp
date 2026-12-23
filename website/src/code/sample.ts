import reading from "../../samples/Reading.kelp?raw";
import shop from "../../samples/Shop.kelp?raw";

const declarations = `${reading}\n${shop}`.split(/\n\n(?=\S)/u).map((part) => part.trimEnd());

const names = (declaration: string, name: string): boolean =>
  new RegExp(String.raw`^[^\n]*\b${name}\b`, "u").test(declaration);

export const sample = (name: string): string => {
  const found = declarations.find(
    (declaration) => !declaration.startsWith("import") && names(declaration, name),
  );
  if (found === undefined) {
    throw new Error(`no sample is called ${name}`);
  }
  return found;
};
