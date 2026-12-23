import * as s from "./primer.css.ts";

const colours: { readonly [key: string]: string } = {
  g: "#f0c95a",
  k: "#dca935",
  o: "#b98a24",
  d: "#93752f",
  r: "#56786d",
  s: "#385a57",
};

const picture = [
  ".........gg.............",
  "........kkkg............",
  "...gg....kko..gg........",
  "..kkkkg...od.gkkk.......",
  "....kkkkk.odgkkkkk......",
  "......kkkgodkkkk........",
  ".........godg...........",
  "..........od...gg.......",
  "..........odg.kkkkk.....",
  "...ggg....odgkkkkkkk....",
  "..kkkkkg..odkkkk........",
  ".kkkkkkkkgod............",
  "....kkkkkgod............",
  "..........od............",
  "..........od..gggg......",
  "..........odgkkkkkk.....",
  "....ggg...odgkkkkkkkk...",
  "..kkkkkkg.odkkkkk.......",
  ".kkkkkkkkgod............",
  "...kkkkkkgod............",
  "..........od............",
  "..........od............",
  "..........od............",
  "..........od............",
  ".........dodd...........",
  "........d.od.d..........",
  "......dd.dood.dd........",
  ".....rrrdrrddrrdrrr.....",
  "...rrrrrrrrrrrrrrrrrr...",
  "..rrssrrrrrrssrrrrssrr..",
  "..rsssssrrsssssssssssr..",
  "..ssssssssssssssssssss..",
] as const;

const parts = [
  {
    name: "Blades",
    says: "Where the work happens. In Kelp: small pieces that only calculate and touch nothing.",
  },
  {
    name: "Stipe",
    says: "The stem that connects them. In Kelp: the first lines, which carry what each piece needs all the way down.",
  },
  {
    name: "Holdfast",
    says: "Not a root: a grip. It holds on to rock that was there before. Kelp’s rock is Go, a language many of the world’s servers run on.",
  },
] as const;

export const Anatomy = () => (
  <div class={s.anatomy}>
    <svg
      class={s.plant}
      viewBox={`0 0 24 ${picture.length}`}
      shape-rendering="crispEdges"
      role="img"
      aria-label="A kelp plant drawn in pixels, with blades, a stipe and a holdfast on a rock"
    >
      {picture.flatMap((row, y) =>
        row
          .split("")
          .flatMap((cell, x) =>
            cell === "." ? (
              []
            ) : (
              <rect key={`${x}-${y}`} x={x} y={y} width="1" height="1" fill={colours[cell]} />
            ),
          ),
      )}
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
