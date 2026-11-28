import { useEffect, useState } from "react";
import { duration, plural } from "./format";
import { ArrowLeftIcon, CheckIcon, RunningIcon } from "./Icons";
import { Commands } from "./parts";
import { readEvents } from "./progress";
import type { Result, ReviewEvent } from "./types";

export interface RunState {
  id: string;
  note: string;
  startedAt: number;
  events: ReviewEvent[];
  done: boolean;
  result?: Result;
  lost: boolean;
  stopping: boolean;
}

interface Props {
  run: RunState;
  change: string;
  onHome: () => void;
  onStop: () => void;
  onFindings: () => void;
}

function useNow(active: boolean): number {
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

export function ReviewProgress({
  run,
  change,
  onHome,
  onStop,
  onFindings,
}: Props) {
  const [confirming, setConfirming] = useState(false);
  const now = useNow(!run.done);
  const progress = readEvents(run.events);
  const first = run.events[0] ? Date.parse(run.events[0].at) : NaN;
  const started = Number.isNaN(first)
    ? run.startedAt
    : Math.min(first, run.startedAt);
  const doneCount = progress.reviewers.filter(
    (reviewer) => reviewer.done,
  ).length;
  const result = run.result;

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <button type="button" className="link-button back" onClick={onHome}>
            <ArrowLeftIcon />
            Home
          </button>
          <h1 className="page-title">
            {run.done ? "Review of" : "Reviewing"} {change || "this branch"}
          </h1>
          <p className="muted" aria-live="polite">
            {run.done
              ? "Finished"
              : run.stopping
                ? "Stopping the review…"
                : `Started ${duration(Math.max(0, (now - started) / 1000))} ago`}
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

      {confirming && !run.done && (
        <div
          className="card card-warning"
          role="alertdialog"
          aria-labelledby="stop-title"
        >
          <p id="stop-title" className="strong">
            Stop the review?
          </p>
          <p className="muted">Requests already sent are still recorded.</p>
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
              onClick={() => setConfirming(false)}
            >
              Keep running
            </button>
          </div>
        </div>
      )}

      {run.lost && !run.done && (
        <p className="card card-warning" role="status">
          Lost the connection to trestle ui. Trying again.
        </p>
      )}

      {result && !result.review && (
        <section
          className="card card-problem"
          role="alert"
          aria-labelledby="problem-title"
        >
          <h2 id="problem-title" className="problem-title">
            The review did not run
          </h2>
          {result.problem && <p>{result.problem}</p>}
          {result.hint && <Commands text={result.hint} />}
        </section>
      )}

      {result?.review && (
        <section className="card hero" aria-label="Result">
          <p>The review is done.</p>
          <button
            type="button"
            className="button button-primary"
            onClick={onFindings}
          >
            See the findings
          </button>
        </section>
      )}

      <div className="progress-grid">
        <section className="card" aria-labelledby="stages-title">
          <h2 id="stages-title" className="card-title">
            Stages
          </h2>
          {progress.stages.length === 0 ? (
            <p className="muted">{run.done ? "No stage ran." : "Starting…"}</p>
          ) : (
            <ol className="stages">
              {progress.stages.map((stage, index) => {
                const current = !stage.done && !run.done;
                return (
                  <li
                    key={`${stage.name}-${index}`}
                    className={
                      stage.done
                        ? "stage is-done"
                        : current
                          ? "stage is-current"
                          : "stage is-stopped"
                    }
                    aria-current={current ? "step" : undefined}
                  >
                    <span className="stage-mark">
                      {stage.done ? (
                        <CheckIcon />
                      ) : current ? (
                        <RunningIcon />
                      ) : null}
                    </span>
                    <span className="stage-name">{stage.name}</span>
                    <span className="stage-time muted">
                      {stage.done ? duration(stage.seconds) : ""}
                    </span>
                  </li>
                );
              })}
            </ol>
          )}
        </section>

        <div className="stack">
          <section className="card" aria-labelledby="reviewers-title">
            <div className="card-head">
              <h2 id="reviewers-title" className="card-title">
                Reviewers
              </h2>
              {progress.total > 0 && (
                <span className="muted">
                  {doneCount} of {progress.total} done
                </span>
              )}
            </div>
            {progress.reviewers.length === 0 ? (
              <p className="muted">
                {progress.total > 0
                  ? `${plural(progress.total, "reviewer", "reviewers")} to come.`
                  : "None started yet."}
              </p>
            ) : (
              <ul className="reviewers">
                {progress.reviewers.map((reviewer) => (
                  <li
                    key={reviewer.name}
                    className={
                      reviewer.done || run.done
                        ? "reviewer"
                        : "reviewer is-active"
                    }
                  >
                    <span className="strong">{reviewer.name}</span>
                    <span className="muted">
                      {reviewer.done || !run.done ? reviewer.state : "Stopped"}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>

          {progress.notices.length > 0 && (
            <section className="card" aria-labelledby="log-title">
              <h2 id="log-title" className="card-title">
                Log
              </h2>
              <ul className="log">
                {progress.notices.map((notice, index) => (
                  <li key={index}>{notice}</li>
                ))}
              </ul>
            </section>
          )}

          {run.note.trim() !== "" && (
            <section className="card" aria-labelledby="note-title">
              <h2 id="note-title" className="card-title">
                Your note
              </h2>
              <p className="muted prewrap">{run.note}</p>
            </section>
          )}
        </div>
      </div>
      {!run.done && (
        <p className="muted">
          You can leave this page. The review keeps running.
        </p>
      )}
    </div>
  );
}
