import { describe, expect, test } from "bun:test";
import { formatCost } from "./ui";

describe("formatCost", () => {
  test("drops cents for whole dollars and groups thousands", () => {
    expect(formatCost(0)).toBe("$0");
    expect(formatCost(70)).toBe("$70");
    expect(formatCost(1250)).toBe("$1,250");
    expect(formatCost(1234567)).toBe("$1,234,567");
  });

  test("shows two decimals for fractional amounts", () => {
    expect(formatCost(70.5)).toBe("$70.50");
    expect(formatCost(1250.25)).toBe("$1,250.25");
  });
});
