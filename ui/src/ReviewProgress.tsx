import { useEffect, useState } from "react";
import { duration } from "./format";
import { ArrowLeftIcon, CheckIcon, DashIcon, RunningIcon } from "./Icons";
import { Commands, VerdictBanner } from "./parts";
import {
  elapsed,
  readEvents,
  type End,
  type Plan,
  type Step,
} from "./progress";
import type { Result, ReviewEvent } from "./types";

export interface RunState {
  id: string;
  note: string;
  plan: Plan;
  startedAt: number;
  events: ReviewEvent[];
  done: boolean;
  result?: Result;
  lost: boolean;
  stopping: boolean;
}

// endOf is how a run ended, for the steps.
export function endOf(run: RunState): End {
  if (!run.done) {
    return "";
  }
  return run.result?.review ? "review" : "failed";
}

interface Props {
  run: RunState;
  change: string;
  onHome: () => void;
  onStop: () => void;
  onFindings: () => void;
}

// useNow is the time, again each second while active.
export function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) {
      return undefined;
    }
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  return now;
}

const stepWords: Record<Step["state"], string> = {
  pending: "Waiting",
  active: "Running",
  done: "Done",
  skipped: "Skipped",
  stopped: "Stopped",
};

function StepMark({ state }: { state: Step["state"] }) {
  if (state === "done") {
    return <CheckIcon />;
  }
  if (state === "active") {
    return <RunningIcon />;
  }
  if (state === "skipped" || state === "stopped") {
    return <DashIcon />;
  }
  return <span className="step-dot" />;
}

export function ReviewProgress({
  run,
  change,
  onHome,
  onStop,
  onFindings,
}: Props) {
  const [confirming, setConfirming] = useState(false);
  const now = useNow(!run.done);
  const end = endOf(run);
  const progress = readEvents(run.events, run.plan, end);
  const seconds = elapsed(progress, run.startedAt, now, run.done);
  const current = progress.steps.find((step) => step.state === "active");
  const result = run.result;
  const subject = change || "this branch";

  let status: string;
  if (run.stopping && !run.done) {
    status = "Stopping the review…";
  } else if (run.done) {
    status = `Took ${duration(seconds)}`;
  } else {
    status = `Running for ${duration(seconds)}`;
  }

  return (
    <div className="page">
      <div className="page-head page-head-split">
        <div className="page-head-text">
          <button type="button" className="back-link" onClick={onHome}>
            <ArrowLeftIcon />
            Home
          </button>
          <h1 className="title" data-align="page">
            {run.done ? "Review of" : "Reviewing"} {subject}
          </h1>
          <p className="muted numeric" data-align="page">
            {status} · {progress.passed} of {progress.steps.length} steps done
          </p>
          <p className="visually-hidden" aria-live="polite">
            {run.done
              ? "The review ended."
              : run.stopping
                ? "Stopping the review."
                : (current?.label ?? "")}
          </p>
        </div>
        {!run.done && !confirming && (
          <button
            type="button"
            className="button button-danger"
            disabled={run.stopping}
            onClick={() => setConfirming(true)}
          >
            Stop review
          </button>
        )}
      </div>

      <progress
        className="bar"
        max={progress.steps.length}
        value={progress.passed}
        aria-label="Steps done"
        data-align="page"
      />

      {confirming && !run.done && (
        <div
          className="callout tone-box-medium"
          role="alertdialog"
          aria-labelledby="stop-title"
          aria-describedby="stop-help"
          data-align="page"
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              setConfirming(false);
            }
          }}
        >
          <p id="stop-title" className="callout-title">
            Stop the review?
          </p>
          <p id="stop-help">Requests already sent are still recorded.</p>
          <div className="actions">
            <button
              type="button"
              className="button button-danger"
              onClick={() => {
                setConfirming(false);
                onStop();
              }}
            >
              Stop it
            </button>
            <button
              type="button"
              className="button"
              autoFocus
              onClick={() => setConfirming(false)}
            >
              Keep running
            </button>
          </div>
        </div>
      )}

      {run.lost && !run.done && (
        <p className="callout tone-box-medium" role="status" data-align="page">
          Lost the connection to trestle ui. Trying again.
        </p>
      )}

      {result && !result.review && (
        <section
          className="callout tone-box-high"
          role="alert"
          aria-labelledby="problem-title"
          data-align="page"
        >
          <h2 id="problem-title" className="callout-title">
            The review did not run
          </h2>
          {result.problem && <p>{result.problem}</p>}
          {result.hint && <Commands text={result.hint} />}
        </section>
      )}

      {result?.review && (
        <VerdictBanner
          review={result.review}
          action={
            <button
              type="button"
              className="button button-primary"
              onClick={onFindings}
            >
              See the findings
            </button>
          }
        />
      )}

      <div className="progress-grid">
        <section
          className="card"
          aria-labelledby="steps-title"
          data-align="page"
        >
          <h2 id="steps-title" className="headline">
            Steps
          </h2>
          <ol className="steps">
            {progress.steps.map((step) => (
              <li
                key={step.key}
                className={`step is-${step.state}`}
                aria-current={step.state === "active" ? "step" : undefined}
              >
                <span className="step-mark">
                  <StepMark state={step.state} />
                </span>
                <span className="step-name">
                  {step.label}
                  {step.retrying && (
                    <span className="muted normal">, retrying</span>
                  )}
                </span>
                <span className="step-time numeric">
                  {step.state === "done" && step.seconds > 0
                    ? duration(step.seconds)
                    : step.state === "done"
                      ? ""
                      : end === "failed" && step.state === "pending"
                        ? "Not run"
                        : stepWords[step.state]}
                </span>
              </li>
            ))}
          </ol>
        </section>

        <div className="progress-side">
          <section className="card" aria-labelledby="reviewers-title">
            <div className="card-head">
              <h2 id="reviewers-title" className="headline">
                Reviewers
              </h2>
              {progress.total > 0 && (
                <span className="muted numeric">
                  {progress.reviewersDone} of {progress.total} done
                </span>
              )}
            </div>
            {progress.reviewers.length === 0 ? (
              <p className="muted">
                {run.done ? "No reviewer started." : "None started yet."}
              </p>
            ) : (
              <ul className="reviewer-rows">
                {progress.reviewers.map((reviewer) => (
                  <li
                    key={reviewer.name}
                    className={`reviewer-row is-${reviewer.state}`}
                  >
                    <span className="step-mark">
                      {reviewer.state === "done" ? (
                        <CheckIcon />
                      ) : reviewer.state === "running" ? (
                        <RunningIcon />
                      ) : reviewer.state === "stopped" ? (
                        <DashIcon />
                      ) : (
                        <span className="step-dot" />
                      )}
                    </span>
                    <span className="reviewer-name">{reviewer.name}</span>
                    <span className="reviewer-activity">
                      {reviewer.activity}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>

          {run.note.trim() !== "" && (
            <section className="card" aria-labelledby="note-title">
              <h2 id="note-title" className="headline">
                Your note
              </h2>
              <p className="muted prewrap">{run.note}</p>
            </section>
          )}

          {progress.notices.length > 0 && (
            <details className="log">
              <summary>Log ({progress.notices.length})</summary>
              <ul>
                {progress.notices.map((notice, index) => (
                  <li key={index}>{notice}</li>
                ))}
              </ul>
            </details>
          )}
        </div>
      </div>
      {!run.done && (
        <p className="caption" data-align="page">
          You can leave this page. The review keeps running.
        </p>
      )}
    </div>
  );
}
