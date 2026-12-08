import { describe, expect, test } from "bun:test";
import { hintForDrop, isNoopDrop, rankIndexesFor } from "./ranking";
import type { Issue } from "./types";

const mk = (key: string, rankIndex: number) => ({ key, rankIndex }) as Issue;
const list = [mk("A", 0), mk("B", 1), mk("C", 2)];
const map = new Map(list.map((i) => [i.key, i]));

describe("ranking", () => {
  test("hint uses the next visible neighbour, else the previous one", () => {
    expect(hintForDrop(list, 0, ["X"])).toEqual({ rankBeforeKey: "A", rankAfterKey: "" });
    expect(hintForDrop(list, 3, ["X"])).toEqual({ rankBeforeKey: "", rankAfterKey: "C" });
    expect(hintForDrop(list, 1, ["A"])).toEqual({ rankBeforeKey: "B", rankAfterKey: "" });
    expect(hintForDrop([], 0, ["X"])).toEqual({ rankBeforeKey: "", rankAfterKey: "" });
  });

  test("dropping onto its own slot is a no-op", () => {
    expect(isNoopDrop(list, 1, "B")).toBe(true);
    expect(isNoopDrop(list, 2, "B")).toBe(true);
    expect(isNoopDrop(list, 0, "B")).toBe(false);
  });

  test("rank indexes fall strictly between neighbours", () => {
    const [x, y] = rankIndexesFor(map, ["C", "A"], { rankBeforeKey: "B", rankAfterKey: "" })!;
    expect(x).toBeLessThan(y);
    expect(y).toBeLessThan(1);
    const [z] = rankIndexesFor(map, ["A"], { rankBeforeKey: "", rankAfterKey: "C" })!;
    expect(z).toBeGreaterThan(2);
  });
});
