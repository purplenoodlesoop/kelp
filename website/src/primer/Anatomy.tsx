import * as s from "./primer.css.ts";

type Cell = { readonly x: number; readonly y: number; readonly fill: string };

const width = 44;
const height = 78;
const ground = 68;

const stem = (y: number): number => 21 + Math.sin(y * 0.105) * 3.4 + (ground - y) * 0.055;

const rows = (from: number, to: number): readonly number[] =>
  Array.from({ length: Math.max(0, to - from) }, (_, index) => from + index);

const sideOf = (index: number): number => (index % 2 === 0 ? 1 : -1);

const frond = (y: number, index: number): readonly Cell[] => {
  const length = 11 + ((index * 7) % 6);
  const steps = length * 2;
  return rows(1, steps + 1).flatMap((count) => {
    const along = count / steps;
    const step = along * length;
    const x = Math.round(stem(y) + sideOf(index) * step + along * along * 3);
    const middle = y - step * 0.62 + along * along * length * 0.62;
    const half = 1.7 * Math.sin(Math.PI * Math.min(1, along * 0.92 + 0.08));
    return rows(Math.round(middle - half), Math.round(middle + half) + 1).map((spot, layer) => ({
      x,
      y: spot,
      fill: layer === 0 ? "#f0c95a" : "#dca935",
    }));
  });
};

const float = (y: number, index: number): readonly Cell[] => {
  const x = Math.round(stem(y)) + sideOf(index);
  return [
    { x, y, fill: "#b98a24" },
    { x, y: y - 1, fill: "#f7dd8a" },
    { x: x + sideOf(index), y, fill: "#b98a24" },
  ];
};

const stoneFill = (depth: number): string =>
  depth < 2 ? "#7d9a86" : depth < 5 ? "#56786d" : "#385a57";

const stone: readonly Cell[] = rows(4, width - 4).flatMap((x) => {
  const across = (x - width / 2) / (width / 2 - 4);
  const top = Math.round(height - Math.sqrt(1 - across ** 4) * 9 + Math.sin(x * 0.9) * 0.8);
  return rows(top, height).map((y) => ({ x, y, fill: stoneFill(y - top) }));
});

const grip: readonly Cell[] = [-1.7, -1, -0.4, 0.3, 0.9, 1.6].flatMap((lean) =>
  rows(0, 7).map((step) => ({
    x: Math.round(stem(ground) + lean * step),
    y: ground - 1 + step,
    fill: "#93752f",
  })),
);

const marks = rows(1, 12).map((index) => 5 + index * 5);

const plant: readonly Cell[] = [
  ...marks.flatMap(frond),
  ...rows(6, ground).map((y) => ({ x: Math.round(stem(y)), y, fill: "#93752f" })),
  ...marks.flatMap(float),
  ...stone,
  ...grip,
];

const parts = [
  {
    name: "Blades",
    says: "The blades are where the work happens, and in Kelp those are the functions that only calculate.",
  },
  {
    name: "Stipe",
    says: "This is the stem that connects the blades. In Kelp, the first lines are the stem, carrying what each function needs.",
  },
  {
    name: "Holdfast",
    says: "A holdfast is a grip, not a root, and holds on to rock that was there before. Kelp’s rock is Go, a language many of the world’s servers run on.",
  },
] as const;

export const Anatomy = () => (
  <div class={s.anatomy}>
    <svg
      class={s.plant}
      viewBox={`0 0 ${width} ${height}`}
      shape-rendering="crispEdges"
      role="img"
      aria-label="A kelp plant drawn in pixels, with blades, a stipe and a holdfast on a rock"
    >
      {plant.map((cell, index) => (
        <rect key={index} x={cell.x} y={cell.y} width="1" height="1" fill={cell.fill} />
      ))}
    </svg>
    <dl class={s.labels}>
      {parts.map((part) => (
        <div key={part.name}>
          <dt class={s.label}>{part.name}</dt>
          <dd class={s.says}>{part.says}</dd>
        </div>
      ))}
    </dl>
  </div>
);
