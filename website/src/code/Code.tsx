import { highlight, namesOf } from "./highlight.ts";
import reading from "../../samples/Reading.kelp?raw";
import shop from "../../samples/Shop.kelp?raw";

/** The code on these pages is about one program, and is read with the names of that program. */
const names = namesOf([reading, shop]);

export const Code = ({ source, label }: { readonly source: string; readonly label: string }) => (
  <pre class="code-box" tabIndex={0} aria-label={label}>
    <code dangerouslySetInnerHTML={{ __html: highlight(source, names) }} />
  </pre>
);

export const Chip = ({ source }: { readonly source: string }) => (
  <code class="code-chip" dangerouslySetInnerHTML={{ __html: highlight(source, names) }} />
);
