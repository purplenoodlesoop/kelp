import { Code } from "../code/Code.tsx";
import { sample } from "../code/sample.ts";
import { Water } from "../water/Water.tsx";
import { Anatomy } from "./Anatomy.tsx";
import * as s from "./primer.css.ts";

const inWords = [
  { code: "Int price(Order order)", words: "Give me an order and I’ll give you a whole number." },
  { code: "match order.size", words: "Look at the size, and pick one line below." },
  { code: "Small -> 3", words: "If it’s small, a cup costs 3." },
  { code: "each * order.cups", words: "The last line is the answer: that price times the cups." },
] as const;

export const Primer = () => (
  <article>
    <header class={s.top}>
      <Water className={s.canvas} fixedAt={0.3} />
      <div class={s.headline}>
        <h1 class={s.title}>What the hell is happening?</h1>
        <p class={s.lead}>For people who don’t write programs. Five minutes, no homework.</p>
      </div>
    </header>
    <div class={s.text}>
      <h2>Machines write programs now</h2>
      <p>
        You say what you want in plain words, and an AI writes the program. It takes seconds and it
        often works. Sometimes it also does something you never asked for: it sends a file
        somewhere, deletes a row too many, or hits an error and quietly carries on. The code looks
        fine. That’s the unsettling part.
      </p>
      <p>
        So the slow part has moved. Writing used to be the work. Now the work is trusting: somebody
        has to read what the machine wrote and say yes. And nobody reads ten thousand lines
        carefully on a Tuesday afternoon.
      </p>
      <h2>Think of parcels</h2>
      <p>
        A program is made of small pieces called functions, a bit like parcels passed from hand to
        hand. In most languages every parcel looks the same from outside. One adds two numbers, the
        next one empties your database, and the only way to find out is to open them all.
      </p>
      <p>
        In Kelp, the contents are printed on the outside. “This one reads files.” “This one can
        fail.” “This one only calculates.” And it isn’t a promise by whoever packed it: a program
        called the compiler opens every parcel and compares. If the label leaves something out,
        there is no program to run. It’s not a warning you can click away.
      </p>
      <p>
        You can’t check ten thousand lines on a Tuesday. You can check the labels, and open only the
        parcels that touch something you care about.
      </p>
      <h2>Why a seaweed?</h2>
      <Anatomy />
      <h2>What does it look like?</h2>
      <p>This is real Kelp. It works out what a coffee order costs.</p>
      <Code source={sample("price")} label="The price of an order, in Kelp" />
      <dl class={s.words}>
        {inWords.map((row) => (
          <div key={row.code}>
            <dt class={s.phrase}>{row.code}</dt>
            <dd class={s.says}>{row.words}</dd>
          </div>
        ))}
      </dl>
      <p>
        The label is the first line, and it’s short because there’s nothing to declare. If this
        piece also saved the order somewhere, square brackets would appear in that line and say so.
      </p>
      <h2>Who is making this?</h2>
      <p>
        One person decides what the language is. A group of AI agents write it, test it and hunt for
        each other’s mistakes. So Kelp is also its own experiment: a language for code that machines
        write and people judge, written by machines and judged by a person.
      </p>
      <h2>What it won’t do for you</h2>
      <p>
        The label says what a piece can touch, not whether it’s right. A price function can still
        charge you double. Kelp makes the dangerous parts visible and the rest easy to test, and
        then you still have to look.
      </p>
      <p>
        It’s also very young. Things work, bugs still turn up, and you shouldn’t build your company
        on it yet.
      </p>
      <p class={s.next}>
        <a href="/docs">Want to read some? Start with one function →</a>
      </p>
    </div>
  </article>
);
