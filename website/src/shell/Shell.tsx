import type { ComponentChildren } from "preact";
import { useLocation } from "preact-iso";
import * as s from "./shell.css.ts";

export const repository = "https://github.com/purplenoodlesoop/kelp";

const links = [
  { href: "/primer", label: "Primer" },
  { href: "/docs", label: "Reading Kelp" },
] as const;

const Mark = () => (
  <svg class={s.mark} viewBox="0 0 16 16" aria-hidden="true" shape-rendering="crispEdges">
    <path fill="#93752f" d="M7 1h2v3H7zM8 4h2v4H8zM7 8h2v4H7zM8 12h2v4H8z" />
    <path fill="#dca935" d="M3 3h4v2H3zM10 5h4v2h-4zM2 8h5v2H2zM10 10h4v2h-4z" />
  </svg>
);

export const Shell = ({ children }: { readonly children: ComponentChildren }) => {
  const { path } = useLocation();
  const afloat = path === "/";
  return (
    <>
      <a class={s.skip} href="#main">
        Skip to the text
      </a>
      <header class={afloat ? s.floating : s.header}>
        <a class={s.home} href="/">
          <Mark />
          Kelp
        </a>
        <nav class={s.nav} aria-label="Main">
          {links.map((link) => (
            <a
              key={link.href}
              class={s.link}
              href={link.href}
              aria-current={path.startsWith(link.href) ? "page" : undefined}
            >
              {link.label}
            </a>
          ))}
          <a class={s.link} href={repository}>
            GitHub
          </a>
        </nav>
      </header>
      <main id="main">{children}</main>
    </>
  );
};
