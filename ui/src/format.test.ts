import { describe, expect, it } from "vitest";
import {
  cost,
  duration,
  homeHeading,
  recordedWhen,
  severityName,
  verdict,
} from "./format";
import type { Home, Review } from "./types";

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

describe("verdict", () => {
  const finding = (severity: string, blocking: boolean) =>
    ({ severity, blocking }) as unknown as Review["findings"][number];
  it("words each result", () => {
    const two = [finding("high", true), finding("low", false)];
    expect(verdict(review({ findings: two }))).toEqual({
      word: "Blocked",
      detail: "1 confirmed problem",
      tone: "high",
    });
    expect(
      verdict(review({ ci: "pass", findings: [finding("low", false)] })),
    ).toEqual({ word: "Advisory", detail: "1 low problem", tone: "medium" });
    expect(verdict(review({ ci: "pass", findings: two })).detail).toBe(
      "2 problems",
    );
    expect(
      verdict(
        review({
          status: "no_candidates",
          regressions: [
            { check: "go", test: "a" },
            { check: "go", test: "b" },
          ],
        }),
      ),
    ).toEqual({ word: "Blocked", detail: "2 test regressions", tone: "high" });
    expect(verdict(review({ status: "no_candidates" })).word).toBe(
      "Nothing confirmed",
    );
    expect(verdict(review({ status: "refused_spending_limit" })).word).toBe(
      "Refused spending limit",
    );
  });

  it("names severities once, without the advisory marker", () => {
    expect(severityName("critical")).toBe("Critical");
    expect(severityName("high")).toBe("High");
    expect(severityName("hint")).toBe("Hint");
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

describe("homeHeading", () => {
  const heading = (change: string, ready = true) =>
    homeHeading({ title: "~/src/ledger", ready, change } as Home);
  it("names the change when there is one to review", () => {
    expect(heading("fix/rounding → main · 3 commits · 4 files")).toEqual([
      "fix/rounding → main",
      "3 commits · 4 files",
    ]);
    expect(heading("")).toEqual(["No change found", ""]);
  });
  it("names the repository and branch when there is nothing to review", () => {
    expect(heading("main → main · 0 commits")).toEqual(["ledger · main", ""]);
    expect(heading("main → main · 0 commits", false)).toEqual([
      "ledger · main",
      "",
    ]);
  });
  it("names the repository and branch without a setup", () => {
    expect(heading("fix/rounding → main · 1 commit", false)).toEqual([
      "ledger · fix/rounding",
      "1 commit",
    ]);
    expect(heading("", false)).toEqual(["ledger", ""]);
  });
  it("names only the repository without a branch checked out", () => {
    const detached = "HEAD (merge base with main)";
    expect(heading(`${detached} · 0 commits`, false)).toEqual(["ledger", ""]);
    expect(heading(`${detached} · 2 commits`)).toEqual(["ledger", "2 commits"]);
  });
});
