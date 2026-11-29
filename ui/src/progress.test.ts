import { describe, expect, it } from "vitest";
import { elapsed, readEvents } from "./progress";
import type { ReviewEvent } from "./types";

const at = (second: number) =>
  new Date(Date.UTC(2026, 10, 28, 9, 0, second)).toISOString();

describe("readEvents", () => {
  it("shows every step up front and splits a shared stage at the first check", () => {
    const events: ReviewEvent[] = [
      { kind: "stage", at: at(0), stage: "Indexing the repository" },
      {
        kind: "stage_done",
        at: at(5),
        stage: "Indexing the repository",
        seconds: 5,
      },
      { kind: "stage", at: at(5), stage: "Reviewing" },
      { kind: "reviewers", at: at(5), total: 3 },
      { kind: "reviewer_started", at: at(5), reviewer: "general" },
      { kind: "request", at: at(6), reviewer: "general", request: "finder" },
      { kind: "request", at: at(20), reviewer: "general", request: "checker" },
      { kind: "stage_done", at: at(30), stage: "Reviewing", seconds: 25 },
    ];
    const progress = readEvents(events, { checks: false, modelChecks: true });
    expect(
      progress.steps.map((step) => [step.label, step.state, step.seconds]),
    ).toEqual([
      ["Indexing", "done", 5],
      ["Preparing", "skipped", 0],
      ["Finding problems", "done", 15],
      ["Checking findings", "done", 10],
      ["Model-written checks", "pending", 0],
      ["Finishing", "pending", 0],
    ]);
    expect(progress.passed).toBe(4);
    expect(
      progress.reviewers.map((row) => [row.name, row.state, row.activity]),
    ).toEqual([
      ["general", "running", "Checking findings"],
      ["Reviewer 2", "pending", "Waiting"],
      ["Reviewer 3", "pending", "Waiting"],
    ]);
  });

  it("marks what was running as stopped when a run fails", () => {
    const events: ReviewEvent[] = [
      { kind: "stage", at: at(0), stage: "Repository checks" },
      { kind: "reviewer_started", at: at(1), reviewer: "general" },
    ];
    const progress = readEvents(events, {}, "failed");
    expect(progress.steps.find((step) => step.key === "checks")?.state).toBe(
      "stopped",
    );
    expect(progress.reviewers[0]?.state).toBe("stopped");
  });

  it("never times a run shorter than its finished steps", () => {
    const events: ReviewEvent[] = [
      { kind: "stage", at: at(0), stage: "Repository checks" },
      {
        kind: "stage_done",
        at: at(0),
        stage: "Repository checks",
        seconds: 42,
      },
    ];
    const progress = readEvents(events);
    const first = Date.parse(at(0));
    expect(elapsed(progress, first + 60_000, first + 1000, false)).toBe(42);
    expect(elapsed(progress, 0, first + 90_000, false)).toBe(90);
  });
});
