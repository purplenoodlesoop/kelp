import { hydrate, prerender as ssr } from "preact-iso";
import { App } from "./app/App.tsx";
import { findPage } from "./content.ts";

const titles: { readonly [key: string]: string } = {
  "/": "Kelp: a language for code you didn’t write",
  "/primer": "What the hell is happening? · Kelp",
  "/404": "Nothing grows here · Kelp",
};

const pathOf = (url: string): string => {
  const trimmed = url.replace(/[?#].*$/u, "").replace(/\/$/u, "");
  return trimmed === "" ? "/" : trimmed;
};

const titleFor = (url: string): string => {
  const path = pathOf(url);
  const page = path.startsWith("/docs") ? findPage(path) : undefined;
  return page === undefined ? (titles[path] ?? "Kelp") : `${page.title} · Kelp`;
};

if ("document" in globalThis) {
  const root = globalThis.document.querySelector("#app");
  if (root !== null) {
    hydrate(<App />, root);
  }
}

export const prerender = async (data: { readonly url: string }) => {
  const { html, links } = await ssr(<App />);
  return { html, links, head: { title: titleFor(data.url), lang: "en" } };
};
