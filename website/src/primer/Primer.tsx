import { Chip, Code } from "../code/Code.tsx";
import { sample } from "../code/sample.ts";
import { Water } from "../water/Water.tsx";
import { Anatomy } from "./Anatomy.tsx";
import * as s from "./primer.css.ts";

const inWords = [
  { code: "Int price(Order order)", words: "Takes an order and gives back a whole number." },
  { code: "match order.size", words: "Looks at the size and picks one of the lines below." },
  { code: "Small -> 3", words: "If it’s small, a cup costs 3." },
  {
    code: "each * order.cups",
    words: "The last line is the answer, which is that price times the cups.",
  },
] as const;

export const Primer = () => (
  <article>
    <header class={s.top}>
      <Water className={s.canvas} fixedAt={0.3} />
      <div class={s.headline}>
        <h1 class={s.title}>What the hell is happening?</h1>
        <p class={s.lead}>
          A five-minute guide for people who don’t write programs, with no homework.
        </p>
      </div>
    </header>
    <div class={s.text}>
      <h2>Machines write programs now</h2>
      <p>
        You say what you want in plain words, and an AI writes the program in seconds. It often
        works, though sometimes it also does something you never asked for, like sending a file
        somewhere, deleting a row too many, or hitting an error and quietly carrying on. The
        unsettling part is that the code looks fine.
      </p>
      <p>
        So the slow part has moved. Writing used to be the work; now the work is trusting what the
        machine wrote, because somebody has to read it and say yes. Nobody reads ten thousand lines
        carefully on a Tuesday afternoon.
      </p>
      <h2>Your phone already does this</h2>
      <p>
        When you install an app, your phone tells you what it wants: the camera, your contacts, your
        location. A torch that asks for your contacts looks wrong, and you didn’t have to read a
        line of its code to see that.
      </p>
      <p>
        A program is built from thousands of small functions: one adds up a price, one saves an
        order and another sends an email. In most languages they all look alike from outside, and
        any of them may do anything. In Kelp, every single one lists what it wants right in its
        first line, so if the one that adds up a price suddenly wants the network, you’ll see it.
      </p>
      <p>
        The list can’t lie, because a program called the compiler reads every function and compares
        it with its list. If something is missing from the list, there’s no program to run.
      </p>
      <p>
        You still can’t read ten thousand lines on a Tuesday, but you can skim the first lines and
        read the rest only where something you care about is touched.
      </p>
      <h2>The machine reads it too</h2>
      <p>
        An AI forgets everything between jobs. Ask it to change a program and it starts like a new
        colleague on a Monday, by reading a lot. When every function says on its first line what it
        can touch, the AI can skip most of the rest and guess less. So the list is there for you,
        and even more for the machine, which reads far more code than you ever will.
      </p>
      <h2>Why a seaweed?</h2>
      <Anatomy />
      <h2>What does it look like?</h2>
      <p>This is real Kelp, and it works out what a coffee order costs.</p>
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
        The first line lists no wishes, because this function only calculates. If it also saved the
        order somewhere, square brackets would appear in that line and say so.
      </p>
      <h2>Who is making this?</h2>
      <p>
        One person decides what the language is, while a group of AI agents write it, test it and
        hunt for each other’s mistakes. That makes Kelp its own experiment: a language for code that
        machines write and read and people judge, itself written by machines and judged by a person.
        The first commit is from 19 December 2026, and four days later a real private network was
        running on it.
      </p>
      <h2>What it won’t do for you</h2>
      <p>
        The first line says what a function can touch, not whether it’s right, so a price function
        can still charge you double. Kelp makes the dangerous parts visible and the rest easy to
        test, and then you still have to look.
      </p>
      <p class={s.next}>
        <a href="/docs">Want to read some? Start with one function →</a>
      </p>
    </div>
  </article>
);
