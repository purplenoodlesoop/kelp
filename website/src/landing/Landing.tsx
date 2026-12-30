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
    says: "The order book, and it can fail with a message. Your files, the network and the clock aren’t in the brackets, so the compiler refuses them.",
  },
  {
    code: "(String id)",
    title: "What you hand it",
    says: "The number of the order, as text.",
  },
] as const;

const refusals = {
  sneaky: `error[E0400]: the effect Go is not handled: price does not require it
29 |   Process.print("sold \${order.id}")
   |   ^~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~
    note: price may perform nothing: it is pure
    fix: add Go to the requirements of price`,
  forgotten: `error[E0450]: this match does not cover every case: Huge is missing
24 |   each = match order.size {
   |          ^~~~~~~~~~~~~~~~
    note: add an arm \`Huge -> ...\`, or an \`else -> ...\` arm`,
} as const;

const speeds = [
  { work: "Ten million calls of an effect", kelp: "3.28 ms", go: "3.28 ms", haskell: "6.6 ms" },
  { work: "Read 1,000 records of JSON", kelp: "0.66 ms", go: "1.14 ms", haskell: "3.03 ms" },
  { work: "Sort 10,000 numbers", kelp: "0.90 ms", go: "1.20 ms", haskell: "0.45 ms" },
  {
    work: "Filter, change and add up 10,000 records",
    kelp: "6.6 µs",
    go: "6.6 µs",
    haskell: "96 µs",
  },
  { work: "Put 100,000 things in a map", kelp: "5.3 ms", go: "3.6 ms", haskell: "22.5 ms" },
] as const;

const built = [
  "A compiler that optimizes across modules and is tested against itself on random programs",
  "Tests, property tests, benchmarks, a formatter, and errors that bring their own fix",
  "A private network that runs on it: server, agents, command line and 409 tests",
] as const;

const Hero = () => (
  <section class={s.hero}>
    <h1 class={s.title}>A language for code you didn’t write</h1>
    <p class={s.lead}>
      AI writes more and more of our code. The next AI has to read it, and somebody still has to say
      “yes, ship it”. In Kelp, the first line of every function tells them both what it can touch:
      the network, a file, a database, or nothing at all. And the compiler makes sure it’s true.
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

const Refused = ({ says, label }: { readonly says: string; readonly label: string }) => (
  <pre class={`code-box ${s.refused}`} tabIndex={0} aria-label={label}>
    <code>{says}</code>
  </pre>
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
    <p>Let somebody slip a print into it, and there is no program:</p>
    <Refused says={refusals.sneaky} label="What the compiler says to a hidden effect" />
  </section>
);

const Pretend = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Try it without the real thing</h2>
    <p>
      <Chip source="Orders" /> is only a promise until somebody keeps it. The shop keeps it with a
      database, and a test keeps it with one coffee and four lines. The function can’t tell the
      difference.
    </p>
    <Code source={sample("withOneOrder")} label="A pretend order book for tests" />
  </section>
);

const Forgotten = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Nothing gets forgotten</h2>
    <p>
      The shop starts selling a huge one. In most languages you now hunt for every place that cares
      about sizes, and miss one. Here the compiler goes and finds them:
    </p>
    <Refused says={refusals.forgotten} label="What the compiler says to a forgotten case" />
    <p>
      The rest of the language works the same way. There is no null to trip on, a function that can
      fail says so on its first line, and dropping a result is an error. Nothing changes behind your
      back either, because nothing changes: an order with one more cup is a new order.
    </p>
  </section>
);

const Real = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Now give it a real database</h2>
    <p>This is all of it, answering the same questions from a file this time:</p>
    <Code source={sample("inDatabase")} label="The order book, kept in a database" />
    <p>
      Kelp writes the SQL for you. You ask in Kelp, so a column that doesn’t exist, or a size
      compared with a name, doesn’t compile. There is no text to get wrong, and nothing to inject
      into.
    </p>
    <Code source={sample("Table")} label="A table of orders" />
    <Code source={sample("biggest")} label="The ten biggest orders" />
  </section>
);

const Types = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Say it once</h2>
    <Code source={sample("Order")} label="The type of an order" />
    <p>
      From that one line Kelp works out how to compare two orders, sort them, print them, store them
      in a table, and read and write them as JSON. Command lines and web requests work the same way,
      so you only have to say what a thing is.
    </p>
    <Code source={sample("menu")} label="Orders as JSON" />
    <Refused says={'[{"id":"7","size":"Large","cups":2}]'} label="What the function answers" />
  </section>
);

const Together = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>A hundred at once</h2>
    <p>
      Ask every roaster for a price, a hundred at a time, and give each two seconds; the slow ones
      are cancelled and cleaned up. <Chip source="with" /> puts the rest of the braces under that
      limit. There are no locks or races, and a task can’t outlive the braces it was started in, so
      no forgotten task is left running somewhere.
    </p>
    <Code source={sample("quotes")} label="Asking many roasters at the same time" />
  </section>
);

const Speed = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>All that, at the speed of Go</h2>
    <p>
      You’d expect to pay for this, but Kelp compiles to plain Go, and most of the brackets and
      handlers vanish on the way. Across our 25 benchmarks, Kelp takes a median of 1.05 times as
      long as hand-written Go, and in the 19 we also wrote in Haskell, about half as long as
      Haskell.
    </p>
    <table class={s.speeds}>
      <thead>
        <tr>
          <th scope="col">Task</th>
          <th scope="col">Kelp</th>
          <th scope="col">Go</th>
          <th scope="col">Haskell</th>
        </tr>
      </thead>
      <tbody>
        {speeds.map((row) => (
          <tr key={row.work}>
            <th scope="row">{row.work}</th>
            <td>{row.kelp}</td>
            <td>{row.go}</td>
            <td>{row.haskell}</td>
          </tr>
        ))}
      </tbody>
    </table>
    <p>
      You don’t wait long for the compiler either. Change a line in an 8,000-line project, and you
      see every error in 0.8 seconds and have the new program 1.4 seconds after that. Here are{" "}
      <a href={`${repository}/blob/main/doc/measurements.md`}>all the numbers</a>, the bad ones too.
    </p>
  </section>
);

const Agents = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>Made for the one who reads most</h2>
    <p>
      An AI starts each job without remembering the last one, so it reads. In most languages it has
      to open a function, and everything that function calls, to learn what might happen. In Kelp
      the first line says what can happen, and the compiler has checked that line.
    </p>
    <p>
      There is one way to write a thing, one way to lay it out, and thirteen words to know. When the
      AI guesses wrong, it hears back in about a second, with the place, the reason and often the
      fix, so the mistakes are gone before you’re asked to look.
    </p>
  </section>
);

const Built = () => (
  <section class={s.panel}>
    <h2 class={s.heading}>It took four days</h2>
    <p>
      Kelp’s first commit is from 19 December 2026. One person decided what the language is, and AI
      agents built it. Four days later, it had:
    </p>
    <ul class={s.list}>
      <li>
        A standard library, plus <a href="/docs/libraries">libraries</a> for databases, web servers,
        SSH, cryptography and firewalls
      </li>
      {built.map((item) => (
        <li key={item}>{item}</li>
      ))}
    </ul>
    <p>
      <a href="https://github.com/purplenoodlesoop/island">That network</a> isn’t a demo. It was
      rewritten from another language, it connects real machines right now, and its tests put it on
      virtual ones that sleep, wake up and lose their connection. You can read all of it, starting
      with the first lines. And here is{" "}
      <a href={`${repository}/milestones`}>what comes next for Kelp</a>.
    </p>
  </section>
);

const Rock = () => (
  <footer class={s.rock}>
    <h2 class={s.bottomTitle}>Kelp has no roots. It holds on to rock.</h2>
    <p class={s.bottomText}>
      Ours is Go. Kelp turns into Go, runs like Go, and uses Go’s libraries as they are, without a
      line of glue. We checked 246 Go packages containing about 47,000 functions, types and fields,
      and all but nine of those members can be used.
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
    <Real />
    <Forgotten />
    <Types />
    <Together />
    <Speed />
    <Agents />
    <Built />
    <Rock />
  </div>
);
