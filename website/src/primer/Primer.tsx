import { Chip, Code } from "../code/Code.tsx";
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
      <h2>Your phone already does this</h2>
      <p>
        When you install an app, your phone tells you what it wants: the camera, your contacts, your
        location. A torch that asks for your contacts looks wrong, and you didn’t have to read a
        line of its code to see that.
      </p>
      <p>
        A program is built from thousands of small functions. One adds up a price, one saves an
        order, one sends an email. In most languages they all look alike from outside, and any of
        them may do anything. In Kelp, every single one lists what it wants, right in its first
        line. If the one that adds up a price suddenly wants the network, you’ll see it.
      </p>
      <p>
        And the list can’t lie. A program called the compiler reads every function and compares it
        with its list. If something is missing from the list, there’s no program to run.
      </p>
      <p>
        You still can’t read ten thousand lines on a Tuesday. But you can skim the first lines, and
        read the rest only where something you care about is touched.
      </p>
      <h2>The machine reads it too</h2>
      <p>
        An AI forgets everything between two jobs. Ask it to change a program and it starts like a
        new colleague on a Monday: by reading, a lot. If every function says on its first line what
        it can touch, it can skip most of the rest and guess less. So the list is there for you, and
        even more for the machine, which reads far more code than you ever will.
      </p>
      <h2>Why a seaweed?</h2>
      <Anatomy />
      <h2>What does it look like?</h2>
      <p>This is real Kelp. It works out what a coffee order costs.</p>
      <Code source={sample("price")} label="The price of an order, in Kelp" />
      <dl class={s.words}>
        {inWords.map((row) => (
          <div key={row.code}>
            <dt>
              <Chip source={row.code} />
            </dt>
            <dd class={s.says}>{row.words}</dd>
          </div>
        ))}
      </dl>
      <p>
        The first line lists no wishes, because this function has none: it only calculates. If it
        also saved the order somewhere, square brackets would appear in that line and say so.
      </p>
      <h2>Who is making this?</h2>
      <p>
        One person decides what the language is. A group of AI agents write it, test it and hunt for
        each other’s mistakes. So Kelp is also its own experiment: a language for code that machines
        write and read and people judge, written by machines and judged by a person.
      </p>
      <h2>What it won’t do for you</h2>
      <p>
        The first line says what a function can touch, not whether it’s right. A price function can
        still charge you double. Kelp makes the dangerous parts visible and the rest easy to test,
        and then you still have to look.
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
