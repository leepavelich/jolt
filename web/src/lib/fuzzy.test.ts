import { describe, expect, test } from "bun:test";
import { fuzzyFilter, fuzzyScore } from "./fuzzy";

describe("fuzzy", () => {
  test("multi-word queries match terms independently", () => {
    expect(fuzzyScore("fast 1", "Issue number 1 — make Jira fast")).not.toBeNull();
    expect(fuzzyScore("fast zzz", "Issue number 1 — make Jira fast")).toBeNull();
  });

  test("subsequence matching", () => {
    expect(fuzzyScore("swbrd", "Switch board")).not.toBeNull();
    expect(fuzzyScore("xyz", "Switch board")).toBeNull();
  });

  test("prefix and contiguous matches rank first", () => {
    const items = ["Toggle theme", "Go to Board", "Switch board: Ops"];
    expect(fuzzyFilter(items, "board", (s) => s)[0]).toBe("Go to Board");
    expect(fuzzyFilter(items, "tog", (s) => s)[0]).toBe("Toggle theme");
  });
});
