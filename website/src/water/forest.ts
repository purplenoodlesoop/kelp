export type Blade = {
  readonly at: number;
  readonly side: -1 | 1;
  readonly length: number;
  readonly girth: number;
  readonly phase: number;
};

export type Strand = {
  readonly x: number;
  readonly height: number;
  readonly girth: number;
  readonly phase: number;
  readonly blades: readonly Blade[];
};

export type Layer = {
  readonly nearness: number;
  readonly shade: number;
  readonly strands: readonly Strand[];
};

export type Forest = {
  readonly world: number;
  readonly layers: readonly Layer[];
};

const chance = (seed: number): (() => number) => {
  const state = { value: seed };
  return () => {
    state.value = Math.imul(state.value + 1_831_565_813, 1);
    const first = Math.imul(state.value ^ (state.value >>> 15), 1 | state.value);
    const second = (first + Math.imul(first ^ (first >>> 7), 61 | first)) ^ first;
    return ((second ^ (second >>> 14)) >>> 0) / 4_294_967_296;
  };
};

const grow = (random: () => number, x: number, height: number, size: number): Strand => {
  const gap = 5.5 + size * 4.5;
  return {
    x,
    height,
    girth: size > 0.8 ? 2 : 1,
    phase: random() * 6.28,
    blades: Array.from({ length: Math.floor(height / gap) }, (_, index) => {
      const at = (index + 0.4 + random() * 0.4) * gap;
      const up = at / height;
      const crown = up > 0.93 ? 1.15 - (up - 0.93) * 8 : 0.62 + up * 0.5;
      return {
        at,
        side: index % 2 === 0 ? 1 : -1,
        length: (15 + random() * 15) * size * crown,
        girth: (1.5 + random() * 1.4) * size,
        phase: random() * 6.28,
      };
    }),
  };
};

const clear = (width: number, open: boolean, spot: number): number =>
  open ? spot * width : width * (0.57 + spot * 0.46);

export const plant = (width: number, height: number, depths: number): Forest => {
  const random = chance(7);
  const world = Math.round(height * depths);
  const narrow = width < 200;
  const layer = (nearness: number, shade: number, size: number, count: number): Layer => {
    const own = height + (world - height) * nearness;
    return {
      nearness,
      shade,
      strands: Array.from({ length: count }, (_, index) =>
        grow(
          random,
          clear(width, narrow, (index + 0.2 + random() * 0.6) / count),
          own - height * ((narrow ? 0.7 : 0.06) + random() * (narrow ? 0.14 : 0.34)),
          size,
        ),
      ),
    };
  };
  const crowd = Math.max(1, width / 360);
  return {
    world,
    layers: [
      layer(0.55, 3, 0.6, Math.round(8 * crowd)),
      layer(0.78, 1.7, 0.85, Math.round(6 * crowd)),
      layer(1, 0, 1.15, Math.round((narrow ? 2 : 5) * crowd)),
    ],
  };
};
