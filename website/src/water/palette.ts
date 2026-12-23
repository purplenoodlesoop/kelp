const pack = (hex: string): number => {
  const value = Number.parseInt(hex.slice(1), 16);
  return ((255 << 24) | ((value & 255) << 16) | (value & 65_280) | ((value >> 16) & 255)) >>> 0;
};

const ramp = (...colours: readonly string[]): Uint32Array => Uint32Array.from(colours, pack);

export const water = ramp(
  "#c4ecd8",
  "#a8e0cd",
  "#7fccbd",
  "#54b0a8",
  "#33918f",
  "#207479",
  "#155a64",
  "#0e4450",
  "#09313d",
  "#06222d",
  "#041822",
);

export const kelp = ramp(
  "#f0c95a",
  "#dca935",
  "#b98a24",
  "#937520",
  "#6b651f",
  "#46501f",
  "#2a3a22",
  "#172822",
);

export const ground = ramp("#7d9a86", "#56786d", "#385a57", "#234244", "#152f35", "#0c2028");

export const foam = pack("#eef6ef");
export const scales = pack("#f4a261");

const order = [
  0, 32, 8, 40, 2, 34, 10, 42, 48, 16, 56, 24, 50, 18, 58, 26, 12, 44, 4, 36, 14, 46, 6, 38, 60, 28,
  52, 20, 62, 30, 54, 22, 3, 35, 11, 43, 1, 33, 9, 41, 51, 19, 59, 27, 49, 17, 57, 25, 15, 47, 7,
  39, 13, 45, 5, 37, 63, 31, 55, 23, 61, 29, 53, 21,
];

export const bayer = Float32Array.from(order, (rank) => rank / 64);
