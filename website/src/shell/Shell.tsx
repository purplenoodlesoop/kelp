import type { ComponentChildren } from "preact";
import { useLocation } from "preact-iso";
import * as s from "./shell.css.ts";

export const repository = "https://github.com/purplenoodlesoop/kelp";

const links = [
  { href: "/primer", label: "Primer" },
  { href: "/docs", label: "Reading Kelp" },
] as const;

const Mark = () => (
  <svg class={s.mark} viewBox="0 0 64 64" aria-hidden="true">
    <path
      fill="none"
      stroke="#b98a24"
      stroke-width="10"
      stroke-linecap="round"
      d="M15 57C10 46 20 40 16 30C13 21 13 15 17 7"
    />
    <path
      fill="#f0c95a"
      d="M22 32C20 23 25 19 29 15C34 10 41 13 47 8C51 5 55 4 61 3C61 9 60 13 56 17C51 22 52 26 45 30C38 34 31 30 22 32Z"
    />
    <path
      fill="#dca935"
      d="M22 34C31 36 38 31 45 35C52 39 51 43 56 48C60 52 61 56 61 61C55 60 51 60 47 57C41 52 34 55 29 50C25 46 20 43 22 34Z"
    />
  </svg>
);

export const Shell = ({ children }: { readonly children: ComponentChildren }) => {
  const { path } = useLocation();
  return (
    <>
      <a class={s.skip} href="#main">
        Skip to the text
      </a>
      <header class={s.header}>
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
