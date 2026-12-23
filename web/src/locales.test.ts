import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import en from "./locales/en.json";
import uk from "./locales/uk.json";

const internal = join(import.meta.dirname, "../../internal");
const go = readdirSync(internal, { recursive: true, encoding: "utf8" })
  .filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"))
  .map((f) => readFileSync(join(internal, f), "utf8"))
  .join("\n");
const all = (re: RegExp) => [...new Set([...go.matchAll(re)].map((m) => m[1]!))];

test("languages have the same keys and variables", () => {
  expect(Object.keys(uk)).toEqual(Object.keys(en));
  const vars = (s: string) => [...s.matchAll(/\{\w+\}/g)].map((m) => m[0]).sort();
  for (const k of Object.keys(en) as (keyof typeof en)[]) {
    expect(vars(uk[k]), k).toEqual(vars(en[k]));
    if (!k.startsWith("settingHelp.")) expect(uk[k], k).not.toBe("");
  }
});

test("every error code of the server is explained", () => {
  const codes = [
    ...all(/apperr\.New\("(\w+)"/g), ...all(/\{"(\w+)", regexp/g), ...all(/decision\{"(\w+)"\}/g), ...all(/\bbad\("(\w+)"/g),
    ...all(/httpError\{http\.\w+, "(\w+)"/g), ...all(/errors\.New\("([a-z]+_[a-z_]+)"\)/g), ...all(/return "(too_many_attempts)"/g), ...all(/return o, "(\w+)"/g), ...all(/e\.Code = "(\w+)"/g),
  ];
  expect(codes.length).toBeGreaterThan(50);
  for (const c of codes) {
    expect(en, c).toHaveProperty([`error.${c}`]);
    expect(en, c).toHaveProperty([`help.${c}`]);
  }
});

test("warnings, mismatches, stages and settings are named", () => {
  const groups: [string, string[]][] = [
    ["warning", all(/Warnings, "(\w+)"/g)],
    ["mismatch", all(/append\(bad, "(\w+)"\)/g)],
    ["stage", all(/Stage\w+\s+= "(\w+)"/g)],
    ["setting", all(/\{Key: "(\w+)"/g)],
  ];
  for (const [prefix, codes] of groups) {
    expect(codes.length, prefix).toBeGreaterThan(5);
    for (const c of codes) expect(en, c).toHaveProperty([`${prefix}.${c}`]);
  }
});
