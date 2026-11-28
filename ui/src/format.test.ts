import { describe, expect, it } from "vitest";
import { cost, duration, outcome, recordedWhen } from "./format";
import type { Review } from "./types";

function review(overrides: Partial<Review>): Review {
  return {
    status: "findings",
    ci: "blocked",
    finished: true,
    base: "",
    head: "",
    findings: [],
    cost_micro_usd: 0,
    cost_known: false,
    ...overrides,
  };
}

describe("outcome", () => {
  const finding = review({}).findings;
  it("words each result", () => {
    const two = [{}, {}] as unknown as typeof finding;
    expect(outcome(review({ findings: two })).text).toBe("2 confirmed");
    expect(outcome(review({ ci: "pass", findings: two })).text).toBe(
      "2 advisory",
    );
    expect(
      outcome(
        review({
          status: "no_candidates",
          regressions: [
            { check: "go", test: "a" },
            { check: "go", test: "b" },
          ],
        }),
      ).text,
    ).toBe("2 regressions");
    expect(outcome(review({ status: "no_candidates" })).text).toBe(
      "Nothing found",
    );
    expect(outcome(review({ status: "refused_spending_limit" })).text).toBe(
      "Refused spending limit",
    );
  });
});

describe("cost", () => {
  it("shows a known cost in dollars", () => {
    expect(cost(review({ cost_known: true, cost_micro_usd: 3_940_000 }))).toBe(
      "$3.94",
    );
    expect(cost(review({ cost_known: false, cost_micro_usd: 3_940_000 }))).toBe(
      "",
    );
  });
});

describe("time", () => {
  it("words durations and dates", () => {
    expect(duration(42)).toBe("42s");
    expect(duration(108)).toBe("1m 48s");
    const now = new Date(2026, 10, 28, 12, 0);
    expect(recordedWhen(new Date(2026, 10, 28, 9, 12).toISOString(), now)).toBe(
      "Today 09:12",
    );
    expect(recordedWhen(new Date(2026, 10, 27, 9, 12).toISOString(), now)).toBe(
      "Yesterday 09:12",
    );
    expect(recordedWhen(new Date(2026, 10, 25, 9, 12).toISOString(), now)).toBe(
      "Nov 25 09:12",
    );
  });
});
