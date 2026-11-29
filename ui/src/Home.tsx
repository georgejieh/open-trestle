import { cost, outcome, recordedWhen, shortCommit } from "./format";
import { RunningIcon } from "./Icons";
import { Command, ErrorCard, Rows } from "./parts";
import type { HistoryRecord, Home as HomeData } from "./types";

// Rows the home screen shows elsewhere: the repository in the top bar and
// the last review in the history.
const hiddenRows = ["Repository", "Last run"];

interface Props {
  home: HomeData | null;
  error: string;
  running: boolean;
  onRetry: () => void;
  onStart: () => void;
  onWatch: () => void;
  onOpen: (record: HistoryRecord) => void;
  onDoctor: () => void;
  onSetup: () => void;
}

// splitChange turns "fix/rounding → main · 3 commits · ..." into the branch
// and the rest.
function splitChange(change: string): [string, string] {
  const [first = "", ...rest] = change.split(" · ");
  return [first, rest.join(" · ")];
}

export function HomeScreen(props: Props) {
  const { home } = props;
  if (props.error !== "") {
    return <ErrorCard message={props.error} retry={props.onRetry} />;
  }
  if (home === null) {
    return <p className="muted">Loading…</p>;
  }
  const [branch, detail] = splitChange(home.change ?? "");
  const rows = home.rows.filter((row) => !hiddenRows.includes(row.label));
  return (
    <div className="stack">
      <h1 className="visually-hidden">Home</h1>
      <section className="card hero" aria-label="Current branch">
        <div className="hero-text">
          <p className="muted">Current branch</p>
          <p className="hero-branch">{branch || "No change found"}</p>
          {detail !== "" && <p className="muted">{detail}</p>}
        </div>
        <div className="actions">
          {props.running ? (
            <button
              type="button"
              className="button button-primary"
              onClick={props.onWatch}
            >
              <RunningIcon />
              Watch the review
            </button>
          ) : home.ready ? (
            <button
              type="button"
              className="button button-primary"
              onClick={props.onStart}
            >
              Review this branch
            </button>
          ) : (
            <div className="hero-setup">
              <p>Set up this repository first. Run this in a terminal:</p>
              <Command command="trestle init" />
            </div>
          )}
        </div>
      </section>

      <div className="card-grid">
        <section className="card" aria-labelledby="setup-title">
          <h2 id="setup-title" className="card-title">
            {home.ready ? "Setup" : "Setup needed"}
          </h2>
          <Rows
            rows={rows}
            rename={(label) =>
              label === "Setup" && home.ready ? "Folder" : label
            }
          />
          <div>
            <button
              type="button"
              className="link-button"
              onClick={props.onSetup}
            >
              Change setup
            </button>
          </div>
        </section>
        <section className="card" aria-labelledby="health-title">
          <h2 id="health-title" className="card-title">
            Health
          </h2>
          <p className="muted">
            Doctor checks the install, the repository, the setup and the keys.
          </p>
          <div>
            <button
              type="button"
              className="link-button"
              onClick={props.onDoctor}
            >
              Run doctor
            </button>
          </div>
        </section>
      </div>

      <section className="card" aria-labelledby="history-title">
        <h2 id="history-title" className="card-title">
          Recent reviews
        </h2>
        {home.history.length === 0 ? (
          <p className="muted">No review yet.</p>
        ) : (
          <div className="history">
            <div className="history-head" aria-hidden="true">
              <span>When</span>
              <span>Change</span>
              <span>Result</span>
              <span>Cost</span>
            </div>
            <ul className="history-list">
              {home.history.map((record) => {
                const result = outcome(record.review);
                return (
                  <li key={record.id}>
                    <button
                      type="button"
                      className="history-row"
                      onClick={() => props.onOpen(record)}
                    >
                      <span className="muted">
                        {recordedWhen(record.recorded_at)}
                      </span>
                      <span className="mono">
                        {shortCommit(record.review.base)} →{" "}
                        {shortCommit(record.review.head)}
                      </span>
                      <span className={`tone-${result.tone} strong`}>
                        {result.text}
                      </span>
                      <span className="muted">{cost(record.review)}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        )}
      </section>
    </div>
  );
}
