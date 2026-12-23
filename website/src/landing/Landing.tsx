import { Chip, Code } from "../code/Code.tsx";
import { sample } from "../code/sample.ts";
import { repository } from "../shell/Shell.tsx";
import { Water } from "../water/Water.tsx";
import * as s from "./landing.css.ts";

const line = [
  {
    code: "Order",
    title: "What you get back",
    says: "An order. If there might be none, this would say so.",
  },
  {
    code: "another",
    title: "Its name",
    says: "As in “another cup, please”.",
  },
  {
    code: "[Orders, Fail<String>]",
    title: "What it can touch",
    says: "The order book, and it can fail with a message. Not your files, not the network, not the clock: they aren’t in the brackets, so the compiler refuses them.",
  },
  {
    code: "(String id)",
    title: "What you hand it",
    says: "The number of the order, as text.",
  },
] as const;

const works = [
  "The language, its library and its tools",
  "Calling Go packages directly, C ones included",
  "Tasks, channels, clean shutdown",
  "Release builds, checked against development builds on random programs",
] as const;

const missing = [
  "It is young: nothing written in it has run for days on end yet",
  "No editor support beyond the command line",
  "It runs through Go only; the browser comes later",
  "Whether it really saves AI bugs, time and tokens: not measured yet",
] as const;

const Hero = () => (
  <section class={s.hero}>
    <h1 class={s.title}>A language for code you didn’t write</h1>
    <p class={s.lead}>
      AI writes more and more of our code. The next AI has to read it, and somebody still has to say
      “yes, ship it”. In Kelp, the first line of every function tells them both what it can touch:
      the network, a file, a database, or nothing at all.
    </p>
    <p class={s.actions}>
      <a class={s.primary} href="/primer">
        What is going on here?
      </a>
      <a class={s.secondary} href="/docs">
        Learn to read it
      </a>
    </p>
  </section>
);

const Signature = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Read one line, know the risk</h2>
    <Code
      source="Order another[Orders, Fail<String>](String id)"
      label="The first line of a function"
    />
    <dl class={s.parts}>
      {line.map((part) => (
        <div key={part.code}>
          <dt class={s.partTitle}>
            {part.title}
            <Chip source={part.code} />
          </dt>
          <dd class={s.partText}>{part.says}</dd>
        </div>
      ))}
    </dl>
  </section>
);

const Pure = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>No brackets? Then it only thinks</h2>
    <p>
      This one works out a price. It has no brackets, so it can’t save, send, delete or look
      anything up. Give it the same order twice and you get the same price twice, always.
    </p>
    <Code source={sample("price")} label="A function that only calculates" />
  </section>
);

const Pretend = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Try it without the real thing</h2>
    <p>
      <Chip source="Orders" /> is only a promise until somebody keeps it. The shop keeps it with a
      database. A test keeps it with one coffee and four lines, and the function can’t tell the
      difference.
    </p>
    <Code source={sample("withOneOrder")} label="A pretend order book for tests" />
  </section>
);

const Agents = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>The AI has to read it too</h2>
    <p>
      An AI starts each job without remembering the last one, so it reads. In most languages it has
      to open a function, and everything that function calls, to learn what might happen. In Kelp
      the first line says it, and the compiler has checked that line. That’s less to read, less to
      guess, and many wrong guesses don’t even compile.
    </p>
  </section>
);

const State = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>How far along is it?</h2>
    <p>
      Far enough to run something real, too young for you to depend on. Our first real program is{" "}
      <a href="https://github.com/purplenoodlesoop/island">the backend of a private network</a>,
      rewritten in Kelp in public. It runs a real network, and its machine tests put it on virtual
      machines that sleep, wake and lose their network.
    </p>
    <div class={s.columns}>
      <div>
        <h3 class={s.small}>Works</h3>
        <ul class={s.list}>
          {works.map((item) => (
            <li key={item}>{item}</li>
          ))}
        </ul>
      </div>
      <div>
        <h3 class={s.small}>Not yet</h3>
        <ul class={s.list}>
          {missing.map((item) => (
            <li key={item}>{item}</li>
          ))}
        </ul>
      </div>
    </div>
  </section>
);

const Rock = () => (
  <footer class={s.rock}>
    <h2 class={s.bottomTitle}>Kelp has no roots. It holds on to rock.</h2>
    <p class={s.bottomText}>
      Ours is Go. Kelp turns into Go, runs like Go, and uses Go’s libraries as they are, without a
      line of glue. We checked 246 Go packages with about 47,000 functions, types and fields in
      them. Kelp can’t use nine.
    </p>
    <Code
      source={`import go "strings" as Strings\n\n${sample("loud")}`}
      label="Calling a Go library"
    />
    <p class={s.actions}>
      <a class={s.primary} href={repository}>
        Look at the source
      </a>
      <a class={s.onDeep} href="/docs/try-it">
        Try it yourself
      </a>
    </p>
  </footer>
);

export const Landing = () => (
  <div class={s.dive}>
    <Water className={s.canvas} />
    <Hero />
    <Signature />
    <Pure />
    <Pretend />
    <Agents />
    <State />
    <Rock />
  </div>
);
