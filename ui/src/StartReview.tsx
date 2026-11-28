import { useId, useState } from "react";
import { ArrowLeftIcon } from "./Icons";
import type { Home, ReviewRequest } from "./types";

interface Props {
  home: Home;
  busy: boolean;
  problem: string;
  conflict: boolean;
  onBack: () => void;
  onStart: (request: ReviewRequest) => void;
  onWatch: () => void;
}

// The note can be long, but the server takes at most 64 KiB in a request.
const maxNote = 16000;

export function StartReview({
  home,
  busy,
  problem,
  conflict,
  onBack,
  onStart,
  onWatch,
}: Props) {
  const [checks, setChecks] = useState(home.checks === "allowed");
  const [modelChecks, setModelChecks] = useState(false);
  const [note, setNote] = useState("");
  const noteId = useId();
  const noteHelp = useId();
  const destination =
    home.rows.find((row) => row.label === "Runs on")?.value ?? "";

  const start = () => {
    if (busy) {
      return;
    }
    onStart({
      checks: checks ? "run" : "skip",
      model_checks: checks && modelChecks,
      note,
    });
  };

  return (
    <form
      className="stack narrow"
      onSubmit={(event) => {
        event.preventDefault();
        start();
      }}
    >
      <div>
        <button type="button" className="link-button back" onClick={onBack}>
          <ArrowLeftIcon />
          Home
        </button>
        <h1 className="page-title">
          Review {home.change?.split(" · ")[0] || "this branch"}
        </h1>
        <p className="muted">
          Reviews the committed changes of this branch. Uncommitted changes are
          not included.
        </p>
      </div>

      <section className="card" aria-label="Review settings">
        <div className="setting">
          <div className="setting-text">
            <label htmlFor="checks" className="strong">
              Repository checks
            </label>
            <p className="muted" id="checks-help">
              Run the repository's own tests in the sandbox, on base and on
              head.
            </p>
          </div>
          <input
            id="checks"
            type="checkbox"
            role="switch"
            className="switch"
            aria-describedby="checks-help"
            checked={checks}
            onChange={(event) => {
              setChecks(event.target.checked);
              if (!event.target.checked) {
                setModelChecks(false);
              }
            }}
          />
        </div>
        {home.checks !== "allowed" && home.checks !== "denied" && (
          <p className="tone-medium">
            The repository checks run this repository's code. Turn them on only
            if you trust it.
          </p>
        )}
        <div className="setting">
          <div className="setting-text">
            <label htmlFor="model-checks" className="strong">
              Model-written checks
            </label>
            <p className="muted" id="model-checks-help">
              {checks
                ? "The checker writes a test for each confirmed finding."
                : "Needs the repository checks."}
            </p>
          </div>
          <input
            id="model-checks"
            type="checkbox"
            role="switch"
            className="switch"
            aria-describedby="model-checks-help"
            checked={checks && modelChecks}
            disabled={!checks}
            onChange={(event) => setModelChecks(event.target.checked)}
          />
        </div>
        <div className="setting">
          <div className="setting-text">
            <span className="strong">Sends source to</span>
            <p className="muted">
              The source is scanned for secrets twice before it is sent.
            </p>
          </div>
          <span className="setting-value">{destination || "Not set up"}</span>
        </div>
      </section>

      <section className="card">
        <label htmlFor={noteId} className="strong">
          Anything the reviewers should know?{" "}
          <span className="muted normal">(optional)</span>
        </label>
        <textarea
          id={noteId}
          className="note"
          rows={5}
          maxLength={maxNote}
          aria-describedby={noteHelp}
          value={note}
          onChange={(event) => setNote(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
              event.preventDefault();
              start();
            }
          }}
        />
        <p className="muted" id={noteHelp}>
          Sent with the change to both models as your note. It steers what they
          look at; it cannot mark a finding as fixed or confirmed.
        </p>
      </section>

      {problem !== "" && (
        <div className="card card-problem" role="alert">
          <p>{problem}</p>
          {conflict && (
            <div>
              <button type="button" className="button" onClick={onWatch}>
                Watch the running review
              </button>
            </div>
          )}
        </div>
      )}

      <div className="form-actions">
        <span className="muted">Ctrl Enter starts the review.</span>
        <div className="actions">
          <button type="button" className="button" onClick={onBack}>
            Back
          </button>
          <button
            type="submit"
            className="button button-primary"
            disabled={busy}
          >
            {busy ? "Starting…" : "Start the review"}
          </button>
        </div>
      </div>
    </form>
  );
}
