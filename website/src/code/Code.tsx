import { highlight } from "./highlight.ts";

export const Code = ({ source, label }: { readonly source: string; readonly label: string }) => (
  <pre class="code-box" tabIndex={0} aria-label={label}>
    <code dangerouslySetInnerHTML={{ __html: highlight(source) }} />
  </pre>
);

export const Chip = ({ source }: { readonly source: string }) => (
  <code class="code-chip" dangerouslySetInnerHTML={{ __html: highlight(source) }} />
);
