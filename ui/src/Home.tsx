import {
  cost,
  plural,
  problemCount,
  recordedWhen,
  shortCommit,
  splitChange,
  verdict,
} from "./format";
import { RunningIcon, StateIcon, Trestle } from "./Icons";
import { ErrorCard, Rows, Skeleton } from "./parts";
import { TerminalAlternative, withoutInit } from "./Setup";
import { SpendingCard } from "./Spending";
import type { HistoryRecord, Home as HomeData, Section } from "./types";

// Rows the home screen shows elsewhere: the repository in the sidebar, the
// spending in its own card and the last review in the history.
const hiddenRows = ["Repository", "Spending", "Last run"];

interface Props {
  home: HomeData | null;
  error: string;
  running: boolean;
  // settingUp is a setup in progress, and notice what one just did.
  settingUp: boolean;
  notice: string;
  doctor: Section[] | null;
  checking: boolean;
  onRetry: () => void;
  onStart: () => void;
  onWatch: () => void;
  onOpen: (record: HistoryRecord) => void;
  onDoctor: () => void;
  onChangeSetup: () => void;
}

export function HomeScreen(props: Props) {
  const { home } = props;
  if (props.error !== "") {
    return (
      <div className="page">
        <h1 className="visually-hidden">Home</h1>
        <ErrorCard message={props.error} retry={props.onRetry} />
      </div>
    );
  }
  if (home === null) {
    return (
      <div className="page">
        <h1 className="visually-hidden">Home</h1>
        <div className="card" data-align="page">
          <Skeleton label="Loading the repository" lines={2} />
        </div>
        <div className="card" data-align="page">
          <Skeleton label="Loading the recent reviews" lines={4} />
        </div>
      </div>
    );
  }
  const [branch, detail] = splitChange(home.change ?? "");
  const rows = withoutInit(
    home.rows.filter((row) => !hiddenRows.includes(row.label)),
  );
  const spending = home.spending ?? [];
  const first = home.history.length === 0;
  const problems = props.doctor ? problemCount(props.doctor) : 0;

  let action;
  if (props.running) {
    action = (
      <button
        type="button"
        className="button button-primary"
        onClick={props.onWatch}
      >
        <RunningIcon />
        Watch the review
      </button>
    );
  } else if (home.ready) {
    action = (
      <button
        type="button"
        className="button button-primary"
        onClick={props.onStart}
      >
        Review this branch
      </button>
    );
  } else {
    action = (
      <button
        type="button"
        className="button button-primary"
        onClick={props.onChangeSetup}
      >
        {props.settingUp ? "Continue the setup" : "Set up this repository"}
      </button>
    );
  }

  return (
    <div className="page">
      {props.notice !== "" && (
        <div className="callout tone-box-ok" role="status" data-align="page">
          <p>{props.notice}</p>
        </div>
      )}
      <section
        className={first ? "card hero is-first" : "card hero"}
        aria-label="Current branch"
        data-align="page"
      >
        {first && home.ready && <Trestle />}
        <div className="hero-text">
          <h1 className="title" data-align="card-text">
            {branch || "No change found"}
          </h1>
          {detail !== "" && <p className="caption">{detail}</p>}
          {first && home.ready && (
            <p className="hero-note">
              Your first review takes a few minutes. You can leave this page
              while it runs.
            </p>
          )}
          {!home.ready && (
            <div className="hero-setup">
              <p>
                Set up this repository first: where the two models run, a
                spending limit and the repository checks.
              </p>
              <TerminalAlternative />
            </div>
          )}
        </div>
        {action && <div className="hero-action">{action}</div>}
      </section>

      <div
        className={
          first
            ? `home-grid is-single${spending.length > 0 ? " is-wide" : ""}`
            : "home-grid"
        }
      >
        {!first && (
          <section
            className="card list-card"
            aria-labelledby="history-title"
            data-align="page"
          >
            <h2 id="history-title" className="headline" data-align="card-text">
              Recent reviews
            </h2>
            <div className="history">
              <div className="history-head" aria-hidden="true">
                <span>Result</span>
                <span>Change</span>
                <span>When</span>
                <span className="numeric">Cost</span>
              </div>
              <ul className="history-list">
                {home.history.map((record) => {
                  const result = verdict(record.review);
                  return (
                    <li key={record.id}>
                      <button
                        type="button"
                        className="history-row"
                        onClick={() => props.onOpen(record)}
                      >
                        <span className="history-result">
                          <span
                            className={`dot tone-${result.tone}`}
                            aria-hidden="true"
                          />
                          <span className="strong">{result.word}</span>
                          {result.detail !== "" && (
                            <span className="muted">{result.detail}</span>
                          )}
                        </span>
                        <span className="mono-small history-change">
                          {shortCommit(record.review.base)} →{" "}
                          {shortCommit(record.review.head)}
                        </span>
                        <span className="muted history-when">
                          {recordedWhen(record.recorded_at)}
                        </span>
                        <span className="muted numeric history-cost">
                          {cost(record.review)}
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          </section>
        )}

        <div className="home-side">
          <section className="card" aria-labelledby="setup-title">
            <div className="card-head">
              <h2 id="setup-title" className="headline">
                {home.ready ? "Setup" : "Setup needed"}
              </h2>
              {home.ready && (
                <button
                  type="button"
                  className="link-button"
                  onClick={props.onChangeSetup}
                >
                  {props.settingUp ? "Continue the setup" : "Change setup"}
                </button>
              )}
            </div>
            <Rows
              rows={rows}
              rename={(label) =>
                label === "Setup" && home.ready ? "Folder" : label
              }
            />
            <div className="status-line">
              {props.doctor && !props.checking && (
                <StateIcon state={problems > 0 ? "fail" : "ok"} />
              )}
              <span className="muted">
                {props.checking || props.doctor === null
                  ? "Doctor checks the install, the repository, the setup and the keys."
                  : problems > 0
                    ? `${plural(problems, "problem", "problems")} found by doctor.`
                    : "No problems found by doctor."}
              </span>
              <button
                type="button"
                className="link-button"
                onClick={props.onDoctor}
              >
                {problems > 0 ? "Open doctor" : "Run doctor"}
              </button>
            </div>
          </section>
          {spending.length > 0 && <SpendingCard keys={spending} />}
        </div>
      </div>
    </div>
  );
}
