// What stands around a program: its functions, its console, and what tells how it ended. It
// is given what the host does for it, and gives back run and explain.
((call, print, over, functions) => {
  "use strict";
  // These are asked for of a value that has none of them: the first by await, the second by
  // JSON.stringify, and the last by whoever does not know that what fails is thrown.
  const asked = new Set(["then", "toJSON", "error"]);
  // What a program reads and there is none of is a mistake, and would only be undefined
  // otherwise: whatever it counts or looks for by that would be told as if it were so.
  const strict = (name, it) => {
    if (it === null || typeof it !== "object") return it;
    if (Array.isArray(it)) return it.map((one) => strict(`one of ${name}`, one));
    for (const key of Object.keys(it)) it[key] = strict(key, it[key]);
    return new Proxy(it, {
      get(it, key) {
        if (typeof key === "symbol" || key in it || asked.has(key)) return it[key];
        throw new TypeError(`${name} has no ${key}, but ${Object.keys(it).join(", ")}`);
      },
    });
  };

  const written = (it) =>
    JSON.stringify(it, (_, value) => {
      if (value instanceof Map) return Object.fromEntries(value);
      if (value instanceof Set) return [...value];
      return typeof value === "bigint" ? String(value) : value;
    });
  const shown = (it) => {
    if (typeof it === "string") return it;
    if (it instanceof Error) return `${it.name}: ${it.message}`;
    try {
      return written(it) ?? String(it);
    } catch {
      return String(it);
    }
  };
  const log = (...all) => print(all.map(shown).join(" "));
  globalThis.console = { log, info: log, debug: log, warn: log, error: log };

  const failures = new WeakMap();
  for (const { name, params: its } of functions) {
    const params = its ?? [];
    const takes = params.length ? `one object, { ${params.join(", ")} }` : "nothing";
    globalThis[name] = async (given = {}, ...more) => {
      const failed = new Error(); // made here, where it knows the line that called
      if (more.length || given === null || typeof given !== "object" || Array.isArray(given))
        throw new TypeError(`${name} takes ${takes}`);
      for (const key of Object.keys(given))
        if (!params.includes(key))
          throw new TypeError(`${name} takes ${takes}, and no ${key}`);
      const { ok, answer } = JSON.parse(await call(name, JSON.stringify(given)));
      if (ok) return strict(`what ${name} returned`, answer);
      failed.message = `${name}: ${JSON.stringify(answer)}`;
      for (const key of Object.keys(answer)) if (!(key in failed)) failed[key] = answer[key];
      failures.set(failed, { name, answer });
      throw failed;
    };
  }

  return {
    // What a program returned is a text, or JSON; nothing is undefined.
    run: async (program) => {
      let well = false;
      try {
        const it = await program();
        const text = it === undefined || typeof it === "string" ? it : written(it);
        well = true;
        return text;
      } finally {
        over(well);
      }
    },
    // Why it stopped, by what it threw.
    explain: (thrown) => {
      const { name, answer } = failures.get(thrown) ?? {};
      return JSON.stringify({
        function: name,
        answer,
        message: thrown instanceof Error ? shown(thrown) : `threw ${shown(thrown)}`,
        unknown: thrown instanceof ReferenceError,
        stack: String(thrown?.stack ?? ""),
      });
    },
  };
});
