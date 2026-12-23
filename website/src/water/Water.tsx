import { useEffect, useRef } from "preact/hooks";
import { plant } from "./forest.ts";
import { type View, paint, sea } from "./paint.ts";
import { type Hand, rest } from "./physics.ts";

type Dive = { readonly depth: () => number; readonly depths: number };

const still: Hand = { x: 0, y: 0, vx: 0, vy: 0 };
const fastest = 320;

const limit = (speed: number): number => Math.max(-fastest, Math.min(fastest, speed));

const swim = (canvas: HTMLCanvasElement, dive: Dive): (() => void) => {
  const context = canvas.getContext("2d", { alpha: false });
  if (context === null) {
    return () => undefined;
  }
  const calm = globalThis.matchMedia("(prefers-reduced-motion: reduce)");
  const state = {
    depth: dive.depth(),
    hand: still,
    touched: -10_000,
    moved: -10_000,
    last: 0,
    request: 0,
    time: 20,
    sea: { at: -1, depth: -1 },
  };
  const measure = () => {
    const box = canvas.getBoundingClientRect();
    const size = box.width < 700 ? 3 : 4;
    const width = Math.max(1, Math.ceil(box.width / size));
    const height = Math.max(1, Math.ceil(box.height / size));
    canvas.width = width;
    canvas.height = height;
    const image = context.createImageData(width, height);
    const view: View = { width, height, pixels: new Uint32Array(image.data.buffer) };
    const backdrop: View = { width, height, pixels: new Uint32Array(width * height) };
    const forest = plant(width, height, dive.depths);
    return { backdrop, forest, image, motions: rest(forest), size, view };
  };
  const stage = { current: measure() };
  const show = (passed: number) => {
    const { backdrop, forest, image, motions, view } = stage.current;
    if (state.time - state.sea.at > 0.08 || Math.abs(state.depth - state.sea.depth) > 0.0002) {
      sea(backdrop, forest.world, state.depth, state.time);
      state.sea = { at: state.time, depth: state.depth };
    }
    view.pixels.set(backdrop.pixels);
    paint(view, forest, state.depth, { time: state.time, passed, hand: state.hand, motions });
    context.putImageData(image, 0, 0);
  };
  const tick = (now: number) => {
    state.request = globalThis.requestAnimationFrame(tick);
    const lively = now - state.touched < 4000;
    if (now - state.last < (lively ? 15 : 32)) {
      return;
    }
    const passed = Math.min(0.05, (now - state.last) / 1000);
    state.last = now;
    state.time += passed;
    state.depth += (dive.depth() - state.depth) * Math.min(1, passed * 9);
    show(passed);
    const fade = Math.exp(-passed * 14);
    state.hand = { ...state.hand, vx: state.hand.vx * fade, vy: state.hand.vy * fade };
  };
  const start = () => {
    globalThis.cancelAnimationFrame(state.request);
    if (calm.matches || document.hidden) {
      state.depth = dive.depth();
      show(0);
    } else {
      state.last = performance.now();
      state.request = globalThis.requestAnimationFrame(tick);
    }
  };
  const resize = () => {
    stage.current = measure();
    state.sea = { at: -1, depth: -1 };
    show(0);
  };
  const scroll = () => {
    state.touched = performance.now();
    if (calm.matches) {
      state.depth = dive.depth();
      show(0);
    }
  };
  const touch = (event: PointerEvent) => {
    const box = canvas.getBoundingClientRect();
    const { size } = stage.current;
    const x = (event.clientX - box.left) / size;
    const y = (event.clientY - box.top) / size;
    const passed = (event.timeStamp - state.moved) / 1000;
    const fresh = passed > 0.15;
    const share = Math.min(1, passed * 30);
    const glide = (old: number, distance: number): number =>
      fresh ? 0 : old + (limit(distance / Math.max(0.004, passed)) - old) * share;
    state.hand = {
      x,
      y,
      vx: glide(state.hand.vx, x - state.hand.x),
      vy: glide(state.hand.vy, y - state.hand.y),
    };
    state.touched = event.timeStamp;
    state.moved = event.timeStamp;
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
