import type { ReviewEvent } from "./types";

export interface StageState {
  name: string;
  seconds: number;
  done: boolean;
}

export interface ReviewerState {
  name: string;
  state: string;
  done: boolean;
}

export interface Progress {
  stages: StageState[];
  reviewers: ReviewerState[];
  total: number;
  notices: string[];
}

const requestWords: Record<string, string> = {
  finder: "Finding problems",
  checker: "Checking findings",
  model: "Writing checks",
};

// readEvents folds a review's events into what the progress screen shows,
// as the terminal app does.
export function readEvents(events: ReviewEvent[]): Progress {
  const progress: Progress = {
    stages: [],
    reviewers: [],
    total: 0,
    notices: [],
  };
  const reviewer = (name: string): ReviewerState => {
    let found = progress.reviewers.find((item) => item.name === name);
    if (found === undefined) {
      found = { name, state: "Starting", done: false };
      progress.reviewers.push(found);
    }
    return found;
  };
  for (const event of events) {
    switch (event.kind) {
      case "stage": {
        const name = event.stage ?? "";
        const last = progress.stages[progress.stages.length - 1];
        if (last !== undefined && last.name === name && !last.done) {
          break;
        }
        progress.stages.push({ name, seconds: 0, done: false });
        break;
      }
      case "stage_done": {
        for (let index = progress.stages.length - 1; index >= 0; index--) {
          const stage = progress.stages[index];
          if (
            stage !== undefined &&
            stage.name === event.stage &&
            !stage.done
          ) {
            stage.done = true;
            stage.seconds = event.seconds ?? 0;
            break;
          }
        }
        break;
      }
      case "reviewers":
        progress.total = event.total ?? 0;
        break;
      case "reviewer_started":
        reviewer(event.reviewer ?? "").state = "Preparing";
        break;
      case "request": {
        let text = requestWords[event.request ?? ""] ?? "Reviewing";
        if (event.retry) {
          text += ", retrying";
        }
        reviewer(event.reviewer ?? "").state = text;
        break;
      }
      case "reviewer_done": {
        const item = reviewer(event.reviewer ?? "");
        item.state = "Done";
        item.done = true;
        break;
      }
      case "notice":
        if (event.text) {
          progress.notices.push(event.text);
        }
        break;
    }
  }
  return progress;
}
