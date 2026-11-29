import type { ReviewEvent } from "./types";

export type StepState = "pending" | "active" | "done" | "skipped" | "stopped";

export interface Step {
  key: string;
  label: string;
  state: StepState;
  // seconds is the time of the step's finished parts.
  seconds: number;
  retrying: boolean;
}

export type ReviewerState = "pending" | "running" | "done" | "stopped";

export interface ReviewerRow {
  name: string;
  state: ReviewerState;
  activity: string;
}

export interface Progress {
  steps: Step[];
  // passed counts the steps behind the furthest one reached, and that one
  // when it is done. It never goes back when a later reviewer prepares again.
  passed: number;
  reviewers: ReviewerRow[];
  total: number;
  reviewersDone: number;
  notices: string[];
  // first and last are the times of the first and the last event, or NaN.
  first: number;
  last: number;
  finishedSeconds: number;
}

// Plan is what the review was asked to run, when this page started it.
export interface Plan {
  checks?: boolean;
  modelChecks?: boolean;
}

// End is how a run ended: with a review, without one, or not yet.
export type End = "review" | "failed" | "";

// The steps of every review, in order, with the stage names that
// trestle review sends for each.
const pipeline: { key: string; label: string; stages: string[] }[] = [
  { key: "index", label: "Indexing", stages: ["Indexing the repository"] },
  { key: "checks", label: "Repository checks", stages: ["Repository checks"] },
  {
    key: "prepare",
    label: "Preparing",
    stages: ["Preparing the review", "Preparing the secret scanner"],
  },
  {
    key: "find",
    label: "Finding problems",
    stages: ["Finding problems", "Reviewing"],
  },
  { key: "check", label: "Checking findings", stages: ["Checking findings"] },
  {
    key: "model",
    label: "Model-written checks",
    stages: ["Model-written checks"],
  },
  { key: "finish", label: "Finishing", stages: ["Finishing"] },
];

const requestWords: Record<string, string> = {
  finder: "Finding problems",
  checker: "Checking findings",
  model: "Reviewing",
};

const retrying = " (retrying)";

interface Track {
  started: boolean;
  open: boolean;
  openedAt: number;
  seconds: number;
  retrying: boolean;
}

// readEvents folds a review's events into the steps, the reviewers and the
// log that the progress screen shows.
export function readEvents(
  events: ReviewEvent[],
  plan: Plan = {},
  end: End = "",
): Progress {
  const tracks = new Map<string, Track>();
  const extra: string[] = [];
  const rows: ReviewerRow[] = [];
  const notices: string[] = [];
  let total = 0;
  let wave = false;

  const track = (key: string): Track => {
    let found = tracks.get(key);
    if (found === undefined) {
      found = {
        started: false,
        open: false,
        openedAt: NaN,
        seconds: 0,
        retrying: false,
      };
      tracks.set(key, found);
    }
    return found;
  };
  const keyOf = (stage: string): string => {
    const name = stage.endsWith(retrying)
      ? stage.slice(0, -retrying.length)
      : stage;
    const step = pipeline.find((item) => item.stages.includes(name));
    if (step) {
      return step.key;
    }
    if (!extra.includes(name)) {
      extra.push(name);
    }
    return name;
  };
  const row = (name: string): ReviewerRow => {
    let found = rows.find((item) => item.name === name);
    if (found === undefined) {
      found = { name, state: "running", activity: "Preparing" };
      rows.push(found);
    }
    return found;
  };

  for (const event of events) {
    const at = Date.parse(event.at);
    switch (event.kind) {
      case "stage": {
        const name = event.stage ?? "";
        if (name === "") {
          break;
        }
        const key = keyOf(name);
        const step = track(key);
        step.retrying = name.endsWith(retrying);
        if (!step.open) {
          step.started = true;
          step.open = true;
          step.openedAt = at;
        }
        if (key === "find" && name.startsWith("Reviewing")) {
          wave = true;
        }
        break;
      }
      case "stage_done": {
        const key = keyOf(event.stage ?? "");
        const step = track(key);
        let seconds = event.seconds ?? 0;
        // Reviewers that run at once share one stage; the checker's first
        // request splits it into finding and checking.
        if (wave && key === "find") {
          const check = track("check");
          if (check.open) {
            const part = Math.min(
              Math.max((at - check.openedAt) / 1000, 0) || 0,
              seconds,
            );
            check.seconds += part;
            check.open = false;
            seconds -= part;
          }
          wave = false;
        }
        step.seconds += seconds;
        step.open = false;
        step.retrying = false;
        break;
      }
      case "reviewers":
        total = event.total ?? 0;
        break;
      case "reviewer_started": {
        const item = row(event.reviewer ?? "");
        item.state = "running";
        item.activity = "Preparing";
        break;
      }
      case "request": {
        const item = row(event.reviewer ?? "");
        item.activity =
          (requestWords[event.request ?? ""] ?? "Reviewing") +
          (event.retry ? ", retrying" : "");
        if (wave && event.request === "checker") {
          const check = track("check");
          if (!check.open) {
            check.started = true;
            check.open = true;
            check.openedAt = at;
          }
        }
        break;
      }
      case "reviewer_done": {
        const item = row(event.reviewer ?? "");
        item.state = "done";
        item.activity = "Done";
        break;
      }
      case "notice":
        if (event.text) {
          notices.push(event.text);
        }
        break;
    }
  }

  const planned = pipeline.filter(
    (item) =>
      tracks.has(item.key) ||
      (item.key === "checks" && plan.checks !== false) ||
      (item.key === "model" && plan.modelChecks === true) ||
      (item.key !== "checks" && item.key !== "model"),
  );
  const finish = planned.length - 1;
  const order = [
    ...planned.slice(0, finish).map((item) => [item.key, item.label]),
    ...extra.map((name) => [name, name]),
    ...planned.slice(finish).map((item) => [item.key, item.label]),
  ] as [string, string][];

  let reached = -1;
  order.forEach(([key], index) => {
    if (tracks.get(key)?.started) {
      reached = index;
    }
  });

  const steps: Step[] = order.map(([key, label], index) => {
    const step = tracks.get(key);
    let state: StepState;
    if (step?.open) {
      state = end === "" ? "active" : end === "review" ? "done" : "stopped";
    } else if (step?.started) {
      state = "done";
    } else if (index < reached || end === "review") {
      state = "skipped";
    } else {
      state = "pending";
    }
    return {
      key,
      label,
      state,
      seconds: step?.seconds ?? 0,
      retrying: (step?.open ?? false) && (step?.retrying ?? false),
    };
  });

  const current = steps[reached];
  const passed =
    end === "review"
      ? steps.length
      : Math.max(reached, 0) +
        (current && (current.state === "done" || current.state === "skipped")
          ? 1
          : 0);

  const reviewers = [...rows];
  for (let index = rows.length; index < total; index++) {
    reviewers.push({
      name: `Reviewer ${index + 1}`,
      state: "pending",
      activity: "Waiting",
    });
  }
  if (end !== "") {
    for (const item of reviewers) {
      if (item.state === "running") {
        item.state = "stopped";
        item.activity = "Stopped";
      }
    }
  }

  const times = events
    .map((event) => Date.parse(event.at))
    .filter((time) => !Number.isNaN(time));
  return {
    steps,
    passed,
    reviewers,
    total: Math.max(total, rows.length),
    reviewersDone: rows.filter((item) => item.state === "done").length,
    notices,
    first: times.length > 0 ? Math.min(...times) : NaN,
    last: times.length > 0 ? Math.max(...times) : NaN,
    finishedSeconds: steps.reduce((sum, step) => sum + step.seconds, 0),
  };
}

// elapsed is how long a run has taken: from its first event to now, or to
// its last event once it ended, and never less than its finished steps.
export function elapsed(
  progress: Progress,
  startedAt: number,
  now: number,
  ended: boolean,
): number {
  const first = Number.isNaN(progress.first) ? startedAt : progress.first;
  const last = ended && !Number.isNaN(progress.last) ? progress.last : now;
  return Math.max((last - first) / 1000, progress.finishedSeconds, 0);
}
