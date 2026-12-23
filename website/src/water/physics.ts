import type { Forest, Layer, Strand } from "./forest.ts";

export type Motion = { readonly offset: Float32Array; readonly speed: Float32Array };

export type Hand = {
  readonly x: number;
  readonly y: number;
  readonly vx: number;
  readonly vy: number;
};

export const spacing = 12;

const reach = 20;
const stiffness = 7;
const tension = 190;
const drag = 2.1;
const grip = 9;

export const rest = (forest: Forest): ReadonlyMap<Strand, Motion> =>
  new Map(
    forest.layers.flatMap((layer) =>
      layer.strands.map((strand): [Strand, Motion] => {
        const nodes = Math.ceil(strand.height / spacing) + 2;
        return [strand, { offset: new Float32Array(nodes), speed: new Float32Array(nodes) }];
      }),
    ),
  );

const between = (values: Float32Array, up: number): number => {
  const place = Math.max(0, up / spacing);
  const low = Math.min(values.length - 1, Math.floor(place));
  const part = place - low;
  const near = values[low] ?? 0;
  return near + ((values[low + 1] ?? near) - near) * part;
};

export const offsetAt = (motion: Motion, up: number): number => between(motion.offset, up);
export const speedAt = (motion: Motion, up: number): number => between(motion.speed, up);

const pull = (hand: Hand, x: number, y: number, nearness: number): number => {
  const dx = x - hand.x;
  const dy = y - hand.y;
  return Math.exp(-(dx * dx + dy * dy) / (2 * reach * reach)) * nearness;
};

type Shape = {
  readonly base: number;
  readonly bottom: number;
  readonly xAt: (strand: Strand, up: number) => number;
};

export const flow = (
  strand: Strand,
  motion: Motion,
  layer: Layer,
  shape: Shape,
  hand: Hand,
  passed: number,
): void => {
  const { offset, speed } = motion;
  const moving = Math.abs(hand.vx) + Math.abs(hand.vy) > 1;
  const steps = Math.max(1, Math.ceil(passed * 120));
  const slice = passed / steps;
  const first = Math.max(1, Math.floor((shape.base - shape.bottom) / spacing) - 8);
  const last = Math.min(offset.length - 1, Math.ceil(shape.base / spacing) + 8);
  for (let step = 0; step < steps; step += 1) {
    for (let node = first; node <= last; node += 1) {
      const here = offset[node] ?? 0;
      const above = offset[node + 1] ?? here;
      const below = offset[node - 1] ?? here;
      const pace = speed[node] ?? 0;
      const up = node * spacing;
      const held = moving
        ? pull(hand, shape.xAt(strand, up) + here, shape.base - up, layer.nearness)
        : 0;
      const push = held * grip * (hand.vx - pace);
      const force = -stiffness * here + tension * (above + below - 2 * here) - drag * pace + push;
      speed[node] = pace + force * slice;
    }
    for (let node = first; node <= last; node += 1) {
      offset[node] = (offset[node] ?? 0) + (speed[node] ?? 0) * slice;
    }
  }
};
