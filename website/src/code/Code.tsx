import { highlight } from "./highlight.ts";
import { code } from "./code.css.ts";

export const Code = ({ source, label }: { readonly source: string; readonly label: string }) => (
  <pre class={code} tabIndex={0} aria-label={label}>
    <code dangerouslySetInnerHTML={{ __html: highlight(source) }} />
  </pre>
);
