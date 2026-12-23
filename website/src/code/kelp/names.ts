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
  ["NamesOnly", ["Lib.Sqlite"]],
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
  ["Random", ["between", "fraction"]],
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
  "orFail",
  "orRaise",
  "runState",
  "secret",
  "toOption",
  "try",
  "unreachable",
  "using",
]);

/** How surely one use of a name says what the name is. */
export const sure = { oneVariable: 1, otherwise: 2, certain: 3 } as const;

/** What a file, or a piece of one, tells about its top-level and imported names. */
export class Names {
  readonly declared = new Map<string, Kind>();
  readonly imported = new Map<string, string>();
  readonly modules = new Set<string>();
  readonly goes = new Set<string>();
  /** Names that nothing binds and that are called somewhere, so they are functions. */
  readonly called = new Set<string>();
  readonly #seen = new Map<string, { readonly kind: Kind; readonly sure: number }>();

  see(name: string, kind: Kind, certainty: number): void {
    if ((this.#seen.get(name)?.sure ?? 0) < certainty) {
      this.#seen.set(name, { kind, sure: certainty });
    }
  }

  /** Whether a capitalized name is a type, an effect or a class, if that can be known. */
  of(name: string): Kind | undefined {
    const declared = this.declared.get(name);
    if (declared !== undefined) {
      return declared;
    }
    const from = this.imported.get(name);
    const known = (homes: ReadonlyMap<string, readonly string[]>): boolean => {
      const modules = homes.get(name);
      return modules !== undefined && (from === undefined || modules.includes(from));
    };
    if (known(effects)) {
      return "effect";
    }
    return known(classes) ? "class" : this.#seen.get(name)?.kind;
  }

  alone(name: string): Kind {
    return this.of(name) ?? "type";
  }

  /** The name before a point, where `member` with a small letter follows. */
  qualifier(name: string, member: string): Kind {
    const kind = this.of(name);
    if (this.goes.has(name) || (kind !== "effect" && kind !== "class")) {
      return "module";
    }
    if (this.declared.has(name)) {
      return kind;
    }
    const own = members.get(name);
    if (own !== undefined) {
      return own.includes(member) ? kind : "module";
    }
    return this.modules.has(name) && !this.imported.has(name) ? "module" : kind;
  }

  /** A name with a small letter that is bound nowhere around it. */
  bare(name: string): Kind | undefined {
    return this.declared.get(name) ?? (preludeFunctions.has(name) ? "function" : undefined);
  }
}
