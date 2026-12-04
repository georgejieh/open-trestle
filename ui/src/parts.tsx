import { useEffect, useRef, useState, type ReactNode } from "react";
import { sentence, severityName, verdict, type Tone } from "./format";
import { AlertIcon, CheckIcon, CrossIcon, DashIcon, StateIcon } from "./Icons";
import type { Finding, Review, Row } from "./types";

// ActionButton runs an action and says whether it worked; while it runs it
// shows working, when given.
export function ActionButton({
  label,
  working,
  done,
  failed,
  run,
}: {
  label: string;
  working?: string;
  done: string;
  failed: string;
  run: () => Promise<void>;
}) {
  const [said, setSaid] = useState("");
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const click = async () => {
    window.clearTimeout(timer.current);
    if (working) {
      setSaid(working);
    }
    try {
      await run();
      setSaid(done);
    } catch {
      setSaid(failed);
    }
    timer.current = window.setTimeout(() => setSaid(""), 2000);
  };
  return (
    <button type="button" className="button button-small" onClick={click}>
      <span aria-live="polite">{said || label}</span>
    </button>
  );
}

// CopyButton copies text with the clipboard API and says whether it worked.
export function CopyButton({
  text,
  label = "Copy",
}: {
  text: string;
  label?: string;
}) {
  return (
    <ActionButton
      label={label}
      done="Copied"
      failed="Copy failed"
      run={() => navigator.clipboard.writeText(text)}
    />
  );
}

// BriefButtons copy the brief for a coding agent that onBrief reads, and
// optionally save it as a file named by download.
export function BriefButtons({
  onBrief,
  label,
  download,
}: {
  onBrief: () => Promise<string>;
  label: string;
  download?: string;
}) {
  return (
    <>
      <ActionButton
        label={label}
        working="Preparing…"
        done="Copied"
        failed="Copy failed"
        run={async () => navigator.clipboard.writeText(await onBrief())}
      />
      {download !== undefined && (
        <ActionButton
          label="Download .md"
          working="Preparing…"
          done="Saved"
          failed="Download failed"
          run={async () => saveMarkdown(download, await onBrief())}
        />
      )}
    </>
  );
}

// saveMarkdown downloads text as a file named name.
function saveMarkdown(name: string, text: string) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([text], { type: "text/markdown" }));
  link.download = name;
  link.click();
  URL.revokeObjectURL(link.href);
}

// Command shows a command to run in a terminal, with a copy button.
export function Command({ command }: { command: string }) {
  return (
    <div className="command">
      <code>{command}</code>
      <CopyButton text={command} />
    </div>
  );
}

// Rows is a list of status rows: a mark, the label, the value and the
// commands that fix the row. Wide rows have the value under the label.
export function Rows({
  rows,
  rename,
  wide = false,
}: {
  rows: Row[];
  rename?: (label: string) => string;
  wide?: boolean;
}) {
  return (
    <dl className={wide ? "rows rows-wide" : "rows"}>
      {rows.map((row, index) => (
        <div className="row" key={`${row.label}-${index}`}>
          <dt>
            <StateIcon state={row.state} />
            <span>{rename ? rename(row.label) : row.label}</span>
          </dt>
          <dd>
            <span className={`row-value tone-${row.state}`}>{row.value}</span>
            {row.next?.map((next, nextIndex) => (
              <Command key={nextIndex} command={next} />
            ))}
          </dd>
        </div>
      ))}
    </dl>
  );
}

// Commands shows newline-separated commands, as a hint carries them.
export function Commands({ text }: { text: string }) {
  const lines = text
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");
  if (lines.length === 0) {
    return null;
  }
  return (
    <div className="commands">
      {lines.map((line, index) => (
        <Command key={index} command={line} />
      ))}
    </div>
  );
}

export function ErrorCard({
  message,
  retry,
}: {
  message: string;
  retry?: () => void;
}) {
  return (
    <div className="callout tone-box-high" role="alert" data-align="page">
      <p className="callout-title">Something went wrong</p>
      <p>{sentence(message)}</p>
      {retry && (
        <div>
          <button type="button" className="button" onClick={retry}>
            Try again
          </button>
        </div>
      )}
    </div>
  );
}

function ToneIcon({ tone }: { tone: Tone }) {
  if (tone === "high") {
    return <CrossIcon />;
  }
  if (tone === "medium") {
    return <AlertIcon />;
  }
  if (tone === "ok") {
    return <CheckIcon />;
  }
  return <DashIcon />;
}

// VerdictBanner says what a review found, in the words of its verdict, with
// the counts behind it on one quiet line.
export function VerdictBanner({
  review,
  action,
  align = "page",
}: {
  review: Review;
  action?: ReactNode;
  align?: string;
}) {
  const result = verdict(review);
  const blocking = review.findings.filter((item) => item.blocking).length;
  const advisory = review.findings.length - blocking;
  const regressions = review.regressions?.length ?? 0;
  const counts: string[] = [];
  if (blocking > 0 && advisory > 0) {
    counts.push(`${advisory} advisory`);
  }
  if (regressions > 0 && blocking > 0) {
    counts.push(
      `${regressions} ${regressions === 1 ? "test regression" : "test regressions"}`,
    );
  }
  return (
    <section
      className={`verdict tone-box-${result.tone}`}
      aria-label="Verdict"
      data-align={align}
    >
      <span className="verdict-icon">
        <ToneIcon tone={result.tone} />
      </span>
      <div className="verdict-text">
        <p className="verdict-line">
          <strong>{result.word}</strong>
          {result.detail !== "" && `: ${result.detail}`}
        </p>
        {counts.length > 0 && (
          <p className="verdict-counts">{counts.join(" · ")}</p>
        )}
        {result.tone === "ok" && (
          <p className="verdict-counts">
            No problem was found and confirmed. That does not prove the change
            is correct.
          </p>
        )}
      </div>
      {action && <div className="verdict-action">{action}</div>}
    </section>
  );
}

// SeverityBadge names a finding's severity; an advisory finding and one that
// its discussion withdrew get a separate quiet marker.
export function SeverityBadge({
  finding,
  withdrawn = false,
}: {
  finding: Finding;
  withdrawn?: boolean;
}) {
  return (
    <span className="severity">
      <span className={`badge badge-${finding.severity}`}>
        {severityName(finding.severity)}
      </span>
      {!finding.blocking && <span className="advisory">Advisory</span>}
      {withdrawn && <span className="advisory">Withdrawn</span>}
    </span>
  );
}

// Skeleton stands in for content that is loading; the label is for screen
// readers.
export function Skeleton({
  label,
  lines = 3,
}: {
  label: string;
  lines?: number;
}) {
  return (
    <div className="skeleton" role="status">
      <span className="visually-hidden">{label}</span>
      {Array.from({ length: lines }, (_, index) => (
        <span key={index} className="skeleton-line" aria-hidden="true" />
      ))}
    </div>
  );
}
