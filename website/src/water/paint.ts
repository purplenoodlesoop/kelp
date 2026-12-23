import type { Blade, Forest, Layer, Strand } from "./forest.ts";
import { bayer, foam, ground, kelp, scales, water } from "./palette.ts";

export type View = {
  readonly width: number;
  readonly height: number;
  readonly pixels: Uint32Array;
};

export type Hand = { readonly x: number; readonly y: number; readonly strength: number };

type Current = { readonly time: number; readonly hand: Hand };

const clamp = (value: number, low: number, high: number): number =>
  Math.max(low, Math.min(high, value));

const grain = (x: number, y: number): number => bayer[((y & 7) << 3) | (x & 7)] ?? 0;

const dot = (view: View, x: number, y: number, colour: number): void => {
  if (x >= 0 && y >= 0 && x < view.width && y < view.height) {
    view.pixels[y * view.width + x] = colour;
  }
};

const leaf = (view: View, x: number, y: number, tone: number): void => {
  const level = clamp(Math.floor(tone + grain(x, y)), 0, kelp.length - 1);
  dot(view, x, y, kelp[level] ?? 0);
};

const pushed = (hand: Hand, x: number, y: number): number => {
  if (hand.strength < 0.02) {
    return 0;
  }
  const dx = x - hand.x;
  const dy = y - hand.y;
  const near = Math.exp(-(dx * dx + dy * dy) / 1500);
  return near * hand.strength * (dx < 0 ? -15 : 15);
};

const sway = (strand: Strand, up: number, time: number): number => {
  const free = (up / strand.height) ** 1.2;
  const slow = Math.sin(time * 0.45 + strand.phase + up * 0.006);
  const quick = Math.sin(time * 0.9 + strand.phase * 2 + up * 0.021);
  const bend = Math.sin(up * 0.0105 + strand.phase * 3) * 7 * Math.min(1, up / 80);
  const crown = Math.max(0, up / strand.height - 0.84) / 0.16;
  return bend + slow * 15 * free + quick * 3 * Math.min(1, up / 60) + crown ** 2 * 26;
};

const sea = (view: View, camera: number, world: number, time: number): void => {
  const rays = Float32Array.from({ length: view.width + view.height }, (_, along) => {
    const wide = Math.sin(along * 0.021 + time * 0.11) * Math.sin(along * 0.043 - time * 0.07);
    return Math.max(0, wide) * 2.4;
  });
  for (let y = 0; y < view.height; y += 1) {
    const depth = (camera + y) / world;
    const level = depth ** 0.72 * (water.length - 1.2) + 0.6;
    const light = Math.max(0, 1 - depth * 1.9);
    for (let x = 0; x < view.width; x += 1) {
      const ray = (rays[x + (y >> 1)] ?? 0) * light;
      const tone = clamp(Math.floor(level - ray + grain(x, y)), 0, water.length - 1);
      view.pixels[y * view.width + x] = water[tone] ?? 0;
    }
  }
};

const blade = (
  view: View,
  one: Blade,
  x: number,
  y: number,
  tone: number,
  current: Current,
): void => {
  const steps = Math.ceil(one.length * 1.6);
  for (let step = 1; step <= steps; step += 1) {
    const along = step / steps;
    const out = along * one.length;
    const flutter = Math.sin(out * 0.26 - current.time * 1.5 + one.phase) * 2.6 * along;
    const rise = out * 0.62 - along * along * one.length * 0.42;
    const drift = along * along * 6;
    const px = Math.round(
      x + one.side * out * 0.92 + drift + pushed(current.hand, x, y) * along * 0.4,
    );
    const middle = y - rise + flutter;
    const half = one.girth * Math.sin(Math.PI * Math.min(1, along * 0.93 + 0.06)) ** 0.7;
    const top = Math.round(middle - half);
    const bottom = Math.round(middle + half);
    for (let py = top; py <= bottom; py += 1) {
      const under = py === bottom && bottom > top ? 0.9 : 0;
      leaf(view, px, py, tone + under + along * 0.5);
    }
  }
  const root = Math.round(x);
  const float = Math.round(y);
  leaf(view, root + one.side, float, tone - 1.1);
  leaf(view, root + one.side, float - 1, tone - 1.4);
  leaf(view, root + one.side * 2, float, tone - 0.9);
};

const strandOf = (
  view: View,
  strand: Strand,
  layer: Layer,
  base: number,
  depthAt: (y: number) => number,
  current: Current,
): void => {
  const xAt = (y: number): number => {
    const x = strand.x + sway(strand, base - y, current.time);
    return x + pushed(current.hand, x, y) * layer.nearness;
  };
  const toneAt = (y: number): number => 0.9 + layer.shade + depthAt(y) * 4.4;
  for (const one of strand.blades) {
    const y = base - one.at;
    if (y > -34 && y < view.height + 34) {
      blade(view, one, xAt(y), y, toneAt(y), current);
    }
  }
  const top = Math.max(0, Math.ceil(base - strand.height));
  for (let y = top; y < Math.min(view.height, base); y += 1) {
    const x = Math.round(xAt(y));
    for (let part = 0; part < strand.girth; part += 1) {
      leaf(view, x + part, y, toneAt(y) + 0.9 + part * 0.7);
    }
  }
};

const hill = (x: number): number =>
  15 + Math.sin(x * 0.024) * 4 + Math.sin(x * 0.071 + 2) * 2 + Math.sin(x * 0.19) * 0.8;

const letters = [
  "01110 01110",
  "10001 10001",
  "10000 10001",
  "10111 10001",
  "10001 10001",
  "01110 01110",
];

const carved = (x: number, y: number): boolean =>
  letters[Math.floor(y / 3)]?.[Math.floor(x / 3)] === "1";

const lit = (view: View, x: number, y: number, tone: number): void => {
  const level = clamp(Math.floor(tone + grain(x, y)), 0, ground.length - 1);
  dot(view, x, y, ground[level] ?? 0);
};

const seabed = (view: View, floor: number): void => {
  if (floor - 30 > view.height) {
    return;
  }
  for (let x = 0; x < view.width; x += 1) {
    const top = floor - hill(x);
    for (let y = Math.max(0, Math.floor(top)); y < view.height; y += 1) {
      lit(view, x, y, 1.5 + (y - top) * 0.15);
    }
  }
};

const rock = (view: View, floor: number, middle: number): void => {
  const wide = 36;
  const tall = 38;
  if (floor - tall > view.height) {
    return;
  }
  for (let dx = -wide; dx <= wide; dx += 1) {
    const across = dx / wide;
    const rough = Math.sin(dx * 0.55) * 1.2 + Math.sin(dx * 0.21) * 1.6;
    const height = Math.round(Math.sqrt(1 - across ** 4) * (tall - 4) + rough);
    for (let up = 0; up < height; up += 1) {
      const x = Math.round(middle) + dx;
      const y = Math.round(floor) - up - 3;
      const inside = carved(dx + 17, tall - 11 - up);
      const shade = 1.9 + across * 0.9 + (height - up) * 0.045;
      lit(view, x, y, inside ? 0 : shade);
    }
  }
};

const roots = (view: View, strand: Strand, floor: number): void => {
  if (floor - 40 > view.height) {
    return;
  }
  const start = floor - hill(strand.x) - 6;
  for (const lean of [-1.5, -0.8, -0.2, 0.4, 1, 1.7]) {
    for (let step = 0; step < 13; step += 1) {
      const x = Math.round(strand.x + lean * step * 0.7);
      leaf(view, x, Math.round(start + step - Math.abs(lean)), 4.2 + step * 0.12);
    }
  }
};

const motes = (view: View, camera: number, time: number): void => {
  const open = view.width < 200;
  const from = open ? 0 : view.width * 0.47;
  const room = view.width - from;
  for (let index = 0; index < (open ? 12 : 34); index += 1) {
    const speed = 3 + (index % 7);
    const reach = view.height + 12;
    const fall = index * 97.3 - time * speed - camera * (0.5 + (index % 5) * 0.13);
    const y = Math.round(((fall % reach) + reach) % reach) - 6;
    const drift = Math.sin(time * 0.6 + index) * 5;
    const x = Math.round(from + ((((index * 61.7 + drift) % room) + room) % room));
    dot(view, x, y, foam);
    if (index % 9 === 0) {
      dot(view, x + 1, y, foam);
      dot(view, x, y + 1, foam);
      dot(view, x + 1, y + 1, foam);
    }
  }
};

const fish = (view: View, camera: number, world: number, time: number): void => {
  const reach = view.width + 90;
  for (let index = 0; index < 7; index += 1) {
    const x = Math.round(((time * 11 + index * 9 + (index % 3) * 5) % reach) - 40);
    const home = world * 0.36 + (index % 4) * 6 + Math.sin(time * 1.3 + index) * 2;
    const y = Math.round(home - camera);
    const tail = Math.floor(time * 5 + index) % 2;
    for (const [dx, dy] of [
      [0, 0],
      [1, 0],
      [2, 0],
      [3, 0],
      [1, -1],
      [2, -1],
      [1, 1],
      [2, 1],
      [-1, tail],
      [-1, -tail],
    ] as const) {
      dot(view, x + dx, y + dy, scales);
    }
    dot(view, x + 3, y, water.at(-1) ?? 0);
  }
};

export const paint = (view: View, forest: Forest, depth: number, current: Current): void => {
  const travel = forest.world - view.height;
  const camera = travel * depth;
  sea(view, camera, forest.world, current.time);
  const floor = forest.world - camera;
  const front = forest.layers.at(-1);
  for (const layer of forest.layers) {
    const own = view.height + travel * layer.nearness;
    const base = own - camera * layer.nearness - 10;
    const depthAt = (y: number): number => clamp((camera + y) / forest.world, 0, 1);
    if (layer === front) {
      seabed(view, floor);
    }
    for (const strand of layer.strands) {
      strandOf(view, strand, layer, base, depthAt, current);
      if (layer === front) {
        roots(view, strand, floor);
      }
    }
    if (layer.nearness < 0.6) {
      fish(view, camera, forest.world, current.time);
    }
  }
  rock(view, floor, view.width * (view.width < 200 ? 0.5 : 0.76));
  motes(view, camera, current.time);
};
