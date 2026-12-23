import * as s from "./pages.css.ts";

export const NotFound = () => (
  <div class={s.lost}>
    <h1 class={s.lostTitle}>Nothing grows here</h1>
    <p>
      This page doesn’t exist. <a href="/">Back to the surface</a>, or{" "}
      <a href="/docs">learn to read Kelp</a>.
    </p>
  </div>
);
