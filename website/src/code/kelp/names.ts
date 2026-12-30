import type { Kind } from "./kind.ts";

/**
 * The effects and classes of the libraries that ship with Kelp, and the module of each: a file does
 * not say whether an imported name is a type, an effect or a class. The same lists are in
 * internal/highlight/names.go, where a test compares them with the libraries.
 */
const effects: ReadonlyMap<string, readonly string[]> = new Map([
  ["Go", ["Std.Prelude"]],
  ["Async", ["Std.Prelude"]],
  ["Fail", ["Std.Prelude"]],
  ["State", ["Std.Prelude"]],
  ["Test", ["Std.Prelude"]],
  ["Bench", ["Std.Prelude"]],
  ["Clock", ["Std.Time"]],
  ["Log", ["Std.Log"]],
  ["Random", ["Std.Random"]],
  ["Calls", ["Lib.Rpc.Client"]],
  ["CallStreams", ["Lib.Rpc.Client"]],
  ["Commands", ["Lib.Command"]],
  ["DBus", ["Lib.DBus"]],
  ["Firewall", ["Lib.Firewall"]],
  ["Http", ["Lib.Http"]],
  ["HttpStreams", ["Lib.Http"]],
  ["Network", ["Lib.Network"]],
  ["Sqlite", ["Lib.Sqlite"]],
  ["WireGuard", ["Lib.WireGuard"]],
]);

const classes: ReadonlyMap<string, readonly string[]> = new Map([
  ["Eq", ["Std.Prelude"]],
  ["Ord", ["Std.Prelude"]],
  ["Show", ["Std.Prelude"]],
  ["Textual", ["Std.Prelude"]],
  ["Hash", ["Std.Prelude"]],
  ["Num", ["Std.Prelude"]],
  ["Integral", ["Std.Prelude"]],
  ["Fractional", ["Std.Prelude"]],
  ["Bounded", ["Std.Prelude"]],
  ["Append", ["Std.Prelude"]],
  ["Empty", ["Std.Prelude"]],
  ["Functor", ["Std.Prelude"]],
  ["Applicative", ["Std.Prelude"]],
  ["Monad", ["Std.Prelude"]],
  ["Foldable", ["Std.Prelude"]],
  ["Traversable", ["Std.Prelude"]],
  ["Known", ["Std.Prelude"]],
  ["Arbitrary", ["Std.Test"]],
  ["Binary", ["Std.Bytes"]],
  ["Bits", ["Std.Bits"]],
  ["FromJson", ["Std.Json"]],
  ["Sink", ["Std.Chan"]],
  ["Source", ["Std.Chan"]],
  ["ToJson", ["Std.Json"]],
  ["Columns", ["Lib.Sqlite"]],
  ["Described", ["Lib.Flags", "Lib.Protobuf"]],
  ["Details", ["Lib.Flags"]],
  ["FromFlag", ["Lib.Flags"]],
  ["Insertable", ["Lib.Sqlite"]],
  ["Interface", ["Lib.DBus"]],
  ["IsColumn", ["Lib.Sqlite"]],
  ["KeyOnBus", ["Lib.DBus"]],
  ["Keyed", ["Lib.Sqlite"]],
  ["LikeItsText", ["Lib.Sqlite"]],
  ["Message", ["Lib.Http", "Lib.Protobuf"]],
  ["MethodOrSignal", ["Lib.DBus"]],
  ["Number", ["Lib.Sqlite"]],
  ["OnBus", ["Lib.DBus"]],
  ["OneField", ["Lib.Sqlite"]],
  ["OneRowEach", ["Lib.Sqlite"]],
  ["OneTable", ["Lib.Sqlite"]],
  ["Ordered", ["Lib.Sqlite"]],
  ["OwnHeader", ["Lib.Http"]],
  ["OwnHeaders", ["Lib.Http"]],
  ["Queried", ["Lib.Query"]],
  ["QueryValue", ["Lib.Query"]],
  ["Row", ["Lib.Sqlite"]],
  ["Storable", ["Lib.Sqlite"]],
  ["Tables", ["Lib.Sqlite"]],
  ["Uploaded", ["Lib.Http"]],
  ["UploadedValue", ["Lib.Http"]],
  ["UsualValue", ["Lib.Flags"]],
  ["Value", ["Lib.Protobuf"]],
  ["Values", ["Lib.DBus"]],
  ["Whole", ["Lib.Sqlite"]],
  ["WithoutFields", ["Lib.Sqlite"]],
  ["Worded", ["Lib.Sqlite"]],
]);

/**
 * The operations and methods of the effects and classes named like a module, whose functions are
 * written the same way: `Random.between` is the effect's, `Random.shuffle` the module's.
 */
const members: ReadonlyMap<string, readonly string[]> = new Map([
  ["Bits", ["and", "or", "xor", "not", "shiftLeft", "shiftRight", "countOnes"]],
  ["DBus", ["ask"]],
  ["Empty", ["empty"]],
  ["Firewall", ["replace", "remove"]],
  ["Go", []],
  ["Hash", ["hash"]],
  ["Http", ["send"]],
  ["Log", ["write"]],
  [
    "Network",
    [
      "interfaces",
      "addWireGuard",
      "remove",
      "bringUp",
      "setAddresses",
      "setRoutes",
      "addRoute",
      "resolve",
    ],
  ],
  ["Random", ["between", "fraction", "bytes"]],
  ["Sqlite", ["read", "write", "begin", "commit", "rollback"]],
  ["Test", ["assert", "assertEqual", "assertNotEqual"]],
  ["WireGuard", ["read", "change"]],
]);

const preludeFunctions: ReadonlySet<string> = new Set([
  "expose",
  "fail",
  "finally",
  "force",
  "getOr",
  "lazy",
  "mapError",
  "orEnd",
  "orFail",
  "orRaise",
  "require",
  "runState",
  "secret",
  "toOption",
  "try",
  "unreachable",
  "using",
]);

const commonVariants: ReadonlySet<string> = new Set([
  "None",
  "Some",
  "Ok",
  "Err",
  "Less",
  "Equal",
  "Greater",
]);

/** An effect or a class of the libraries, unless the name is imported from another module. */
const library = (name: string, from: string | undefined): Kind | undefined => {
  const known = (homes: ReadonlyMap<string, readonly string[]>): boolean => {
    const modules = homes.get(name);
    return modules !== undefined && (from === undefined || modules.includes(from));
  };
  if (known(effects)) {
    return "effect";
  }
  return known(classes) ? "class" : undefined;
};

/** How surely one use of a name says what the name is. */
export const sure = { oneVariable: 1, otherwise: 2, certain: 3 } as const;

/**
 * What a file, or a piece of one, tells about its top-level and imported names. A piece may stand
 * among others, on a page or in an answer: `around` is what those tell, and goes behind what the
 * piece says itself.
 */
export class Names {
  readonly #around: Names | undefined;
  readonly #declared = new Map<string, Kind>();
  readonly #imported = new Map<string, string>();
  readonly #modules = new Set<string>();
  readonly #goes = new Set<string>();
  readonly #variants = new Set<string>();
  readonly #called = new Set<string>();
  readonly #seen = new Map<string, { readonly kind: Kind; readonly sure: number }>();

  constructor(around?: Names) {
    this.#around = around;
  }

  declare(name: string, kind: Kind): void {
    if (kind === "variant") {
      this.#variants.add(name);
    } else {
      this.#declared.set(name, kind);
    }
  }

  import(name: string, module: string): void {
    this.#imported.set(name, module);
  }

  /** A module, or a package of Go, by the name that stands before the point. */
  qualify(name: string, from: "module" | "go"): void {
    (from === "go" ? this.#goes : this.#modules).add(name);
  }

  /** A name that nothing binds is called, so it is a function. */
  call(name: string): void {
    this.#called.add(name);
  }

  see(name: string, kind: Kind, certainty: number): void {
    if ((this.#seen.get(name)?.sure ?? 0) < certainty) {
      this.#seen.set(name, { kind, sure: certainty });
    }
  }

  /** Whether a capitalized name is a type, an effect or a class, if that can be known. */
  of(name: string): Kind | undefined {
    return this.told(name) ?? library(name, this.from(name)) ?? this.used(name);
  }

  /** The kind of a capitalized name that stands alone. */
  alone(name: string): Kind {
    const kind = this.of(name);
    return kind ?? (this.hasVariant(name) || commonVariants.has(name) ? "variant" : "type");
  }

  isModule(name: string): boolean {
    return this.#modules.has(name) || (this.#around?.isModule(name) ?? false);
  }

  isGo(name: string): boolean {
    return (
      this.#goes.has(name) ||
      (!this.#modules.has(name) && !this.#declared.has(name) && (this.#around?.isGo(name) ?? false))
    );
  }

  /** The name before a point, where `member` with a small letter follows. */
  qualifier(name: string, member: string): Kind {
    const kind = this.of(name);
    if (this.isGo(name) || (kind !== "effect" && kind !== "class")) {
      return "module";
    }
    if (this.declares(name) !== undefined) {
      return kind;
    }
    const own = members.get(name);
    if (own !== undefined) {
      return own.includes(member) ? kind : "module";
    }
    return this.isModule(name) && this.from(name) === undefined ? "module" : kind;
  }

  /** A name with a small letter that is bound nowhere around it, if the names tell. */
  bare(name: string): Kind | undefined {
    const known = this.declares(name);
    return known ?? (preludeFunctions.has(name) || this.calls(name) ? "function" : undefined);
  }

  /** What is declared here or, unless this imports it from elsewhere, around it. */
  told(name: string): Kind | undefined {
    const own = this.#declared.get(name) ?? library(name, this.#imported.get(name) ?? "");
    return own ?? this.#around?.told(name);
  }

  declares(name: string): Kind | undefined {
    return this.#declared.get(name) ?? this.#around?.declares(name);
  }

  from(name: string): string | undefined {
    return this.#imported.get(name) ?? this.#around?.from(name);
  }

  used(name: string): Kind | undefined {
    return this.#seen.get(name)?.kind ?? this.#around?.used(name);
  }

  calls(name: string): boolean {
    return this.#called.has(name) || (this.#around?.calls(name) ?? false);
  }

  hasVariant(name: string): boolean {
    return this.#variants.has(name) || (this.#around?.hasVariant(name) ?? false);
  }
}
