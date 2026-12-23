import { useEffect, useRef } from "preact/hooks";
import { plant } from "./forest.ts";
import { type Hand, type View, paint } from "./paint.ts";

type Dive = { readonly depth: () => number; readonly depths: number };

const frame = 1000 / 24;
const still: Hand = { x: 0, y: 0, strength: 0 };

const swim = (canvas: HTMLCanvasElement, dive: Dive): (() => void) => {
  const context = canvas.getContext("2d", { alpha: false });
  if (context === null) {
    return () => undefined;
  }
  const calm = globalThis.matchMedia("(prefers-reduced-motion: reduce)");
  const state = { depth: dive.depth(), hand: still, last: 0, request: 0, time: 20 };
  const measure = () => {
    const box = canvas.getBoundingClientRect();
    const size = box.width < 700 ? 3 : 4;
    const width = Math.max(1, Math.ceil(box.width / size));
    const height = Math.max(1, Math.ceil(box.height / size));
    canvas.width = width;
    canvas.height = height;
    const image = context.createImageData(width, height);
    const view: View = { width, height, pixels: new Uint32Array(image.data.buffer) };
    return { forest: plant(width, height, dive.depths), image, size, view };
  };
  const stage = { current: measure() };
  const show = () => {
    const { forest, image, view } = stage.current;
    paint(view, forest, state.depth, { time: state.time, hand: state.hand });
    context.putImageData(image, 0, 0);
  };
  const tick = (now: number) => {
    state.request = globalThis.requestAnimationFrame(tick);
    if (now - state.last < frame) {
      return;
    }
    const passed = Math.min(0.1, (now - state.last) / 1000);
    state.last = now;
    state.time += passed;
    state.depth += (dive.depth() - state.depth) * Math.min(1, passed * 9);
    state.hand = { ...state.hand, strength: state.hand.strength * 0.95 };
    show();
  };
  const start = () => {
    globalThis.cancelAnimationFrame(state.request);
    if (calm.matches || document.hidden) {
      state.depth = dive.depth();
      show();
    } else {
      state.request = globalThis.requestAnimationFrame(tick);
    }
  };
  const resize = () => {
    stage.current = measure();
    show();
  };
  const scroll = () => {
    if (calm.matches) {
      state.depth = dive.depth();
      show();
    }
  };
  const touch = (event: PointerEvent) => {
    const box = canvas.getBoundingClientRect();
    const { size } = stage.current;
    const speed = Math.hypot(event.movementX, event.movementY);
    state.hand = {
      x: (event.clientX - box.left) / size,
      y: (event.clientY - box.top) / size,
      strength: Math.min(1, state.hand.strength + speed / 60),
    };
  };
  const observer = new ResizeObserver(resize);
  observer.observe(canvas);
  globalThis.addEventListener("scroll", scroll, { passive: true });
  globalThis.addEventListener("pointermove", touch, { passive: true });
  document.addEventListener("visibilitychange", start);
  calm.addEventListener("change", start);
  start();
  return () => {
    globalThis.cancelAnimationFrame(state.request);
    observer.disconnect();
    globalThis.removeEventListener("scroll", scroll);
    globalThis.removeEventListener("pointermove", touch);
    document.removeEventListener("visibilitychange", start);
    calm.removeEventListener("change", start);
  };
};

const scrolled = (): number => {
  const room = document.documentElement.scrollHeight - globalThis.innerHeight;
  return room <= 0 ? 0 : Math.min(1, Math.max(0, globalThis.scrollY / room));
};

export const Water = ({
  className,
  fixedAt,
}: {
  readonly className: string;
  readonly fixedAt?: number;
}) => {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(
    () =>
      canvas.current === null
        ? undefined
        : swim(canvas.current, {
            depth: fixedAt === undefined ? scrolled : () => fixedAt,
            depths: fixedAt === undefined ? 5 : 3,
          }),
    [fixedAt],
  );
  return <canvas ref={canvas} class={className} aria-hidden="true" />;
};
