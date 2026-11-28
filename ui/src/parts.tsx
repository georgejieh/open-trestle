import { useEffect, useRef, useState } from "react";
import { StateIcon } from "./Icons";
import type { Row } from "./types";

// CopyButton copies text with the clipboard API and says whether it worked.
export function CopyButton({
  text,
  label = "Copy",
}: {
  text: string;
  label?: string;
}) {
  const [said, setSaid] = useState("");
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setSaid("Copied");
    } catch {
      setSaid("Copy failed");
    }
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setSaid(""), 2000);
  };
  return (
    <button type="button" className="link-button" onClick={copy}>
      <span aria-live="polite">{said || label}</span>
    </button>
  );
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
// commands that fix the row.
export function Rows({
  rows,
  rename,
}: {
  rows: Row[];
  rename?: (label: string) => string;
}) {
  return (
    <dl className="rows">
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
    <div className="card card-problem" role="alert">
      <p className="problem-title">Something went wrong</p>
      <p>{message}</p>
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
