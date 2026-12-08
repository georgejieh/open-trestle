import { useId, useState } from "react";
import { modifierName, sentence, splitChange } from "./format";
import { ArrowLeftIcon } from "./Icons";
import type { Home, ReviewChoice, ReviewKind, ReviewRequest } from "./types";

// KindRow is one choice of what to review; kind is empty for the automatic
// choice.
interface KindRow {
  kind: ReviewKind | "";
  name: string;
  available: boolean;
  detail: string;
}

const kindNames: Record<ReviewKind, string> = {
  since_last: "Since my last review",
  branch: "This branch",
  last_commit: "Last commit",
  uncommitted: "My uncommitted changes",
  commits: "Two commits",
};

// kindRows are the automatic choice and then each kind the home offers.
function kindRows(choice: ReviewChoice): KindRow[] {
  const rows: KindRow[] = [
    {
      kind: "",
      name: "Automatic",
      available: Boolean(choice.auto),
      detail: sentence((choice.auto ? choice.summary : choice.problem) ?? ""),
    },
  ];
  for (const option of choice.kinds) {
    if (!(option.kind in kindNames)) {
      continue;
    }
    let detail = option.available ? option.summary : option.reason;
    if (option.kind === "commits" && option.available) {
      detail = "the base and head you type";
    }
    rows.push({
      kind: option.kind,
      name: kindNames[option.kind],
      available: option.available,
      detail: sentence(detail ?? ""),
    });
  }
  return rows;
}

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
  const [kind, setKind] = useState<ReviewKind | "">("");
  const [base, setBase] = useState("");
  const [head, setHead] = useState("");
  const noteId = useId();
  const noteHelp = useId();
  const kindId = useId();
  const destination =
    home.rows.find((row) => row.label === "Runs on")?.value ?? "";
  const branch = splitChange(home.change ?? "")[0];
  const modifier = modifierName();
  const choice = home.review_choice;
  const rows = choice ? kindRows(choice) : [];
  const selected = rows.find((row) => row.kind === kind);
  const offersUncommitted = rows.some((row) => row.kind === "uncommitted");
  const ready =
    (selected === undefined || selected.available) &&
    (kind !== "commits" || base.trim() !== "");

  const start = () => {
    if (busy || !ready) {
      return;
    }
    const request: ReviewRequest = {
      checks: checks ? "run" : "skip",
      model_checks: checks && modelChecks,
      note,
    };
    if (kind !== "") {
      request.kind = kind;
    }
    if (kind === "commits") {
      request.base = base;
      request.head = head;
    }
    onStart(request);
  };

  return (
    <form
      className="page narrow"
      onSubmit={(event) => {
        event.preventDefault();
        start();
      }}
    >
      <div className="page-head">
        <button type="button" className="back-link" onClick={onBack}>
          <ArrowLeftIcon />
          Home
        </button>
        <h1 className="title" data-align="page">
          Review {branch || "this branch"}
        </h1>
        <p className="muted" data-align="page">
          {offersUncommitted
            ? "Your uncommitted changes are reviewed only when you choose them below."
            : "Only committed changes are reviewed. Commit any work you want included."}
        </p>
      </div>

      {choice && (
        <fieldset className="card kind-group" data-align="page">
          <legend className="label">What to review</legend>
          <div className="options">
            {rows.map((row) => (
              <label key={row.kind || "auto"} className="option">
                <input
                  type="radio"
                  name={kindId}
                  checked={kind === row.kind}
                  disabled={!row.available}
                  aria-describedby={`${kindId}-${row.kind || "auto"}`}
                  onChange={() => setKind(row.kind)}
                />
                <span className="option-text">
                  <span className="strong">{row.name}</span>
                  <span
                    className="caption"
                    id={`${kindId}-${row.kind || "auto"}`}
                  >
                    {row.detail}
                  </span>
                  {row.kind === "" && row.available && choice.reason && (
                    <span className="caption muted">{choice.reason}</span>
                  )}
                </span>
              </label>
            ))}
          </div>
          {kind === "commits" && (
            <div className="field-row">
              <div className="field">
                <label className="label" htmlFor={`${kindId}-base`}>
                  Base
                </label>
                <input
                  id={`${kindId}-base`}
                  className="input"
                  type="text"
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="main"
                  value={base}
                  onChange={(event) => setBase(event.target.value)}
                />
              </div>
              <div className="field">
                <label className="label" htmlFor={`${kindId}-head`}>
                  Head
                </label>
                <input
                  id={`${kindId}-head`}
                  className="input"
                  type="text"
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="HEAD"
                  value={head}
                  onChange={(event) => setHead(event.target.value)}
                />
              </div>
            </div>
          )}
        </fieldset>
      )}

      <section
        className="card group"
        aria-label="Review settings"
        data-align="page"
      >
        <div className="setting">
          <div className="setting-text">
            <label htmlFor="checks" className="label">
              Repository checks
            </label>
            <p className="caption" id="checks-help">
              Runs this repository's tests in a sandbox on the base and head
              commits.
            </p>
            {home.checks !== "allowed" && home.checks !== "denied" && (
              <p className="caption tone-medium">
                The repository checks run this repository's code. Turn them on
                only if you trust it.
              </p>
            )}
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
        <div className="setting">
          <div className="setting-text">
            <label htmlFor="model-checks" className="label">
              Model-written checks
            </label>
            <p className="caption" id="model-checks-help">
              {checks
                ? "The checker writes a test for each confirmed finding."
                : "Turn on repository checks to use this."}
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
            <span className="label">Sends source to</span>
            <p className="caption">
              The source is scanned for secrets twice before it is sent.
            </p>
          </div>
          <span className="setting-value">{destination || "Not set up"}</span>
        </div>
      </section>

      <section className="card" aria-label="Note" data-align="page">
        <label htmlFor={noteId} className="label">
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
        <p className="caption" id={noteHelp}>
          Both models get this note with the change. It can point them at what
          to look at, but it cannot mark a finding as fixed or confirmed.
        </p>
      </section>

      {problem !== "" && (
        <div className="callout tone-box-high" role="alert" data-align="page">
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

      <div className="form-actions" data-align="page">
        <span className="caption">
          <kbd>{modifier}</kbd> <kbd>Enter</kbd> in the note starts the review.
        </span>
        <div className="actions">
          <button type="button" className="button" onClick={onBack}>
            Back
          </button>
          <button
            type="submit"
            className="button button-primary"
            disabled={busy || !ready}
          >
            {busy ? "Starting…" : "Start the review"}
          </button>
        </div>
      </div>
    </form>
  );
}
