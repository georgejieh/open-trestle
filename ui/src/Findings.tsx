import { useEffect, useRef, useState, type RefObject } from "react";
import { getSource, isUnauthorized } from "./api";
import {
  commitOf,
  cost,
  joinNames,
  lastLine,
  location,
  origin,
  outcome,
  plural,
  proofText,
  severityLabel,
  shortCommit,
} from "./format";
import { CheckIcon } from "./Icons";
import { Commands, CopyButton } from "./parts";
import type { Finding, Review } from "./types";

// context is how many lines show around a finding's lines.
const context = 3;

const severities = ["high", "medium", "low", "hint"] as const;
type Filter = "all" | (typeof severities)[number];

interface SourceEntry {
  lines?: string[];
  error?: string;
}

interface Props {
  review: Review | null;
  when: string;
  onHome: () => void;
  onUnauthorized: () => void;
}

export function Findings({ review, when, onHome, onUnauthorized }: Props) {
  const [filter, setFilter] = useState<Filter>("all");
  const [selected, setSelected] = useState("");
  const [sources, setSources] = useState<Record<string, SourceEntry>>({});
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    setFilter("all");
    setSelected("");
  }, [review]);

  const shown =
    review?.findings.filter(
      (finding) => filter === "all" || finding.severity === filter,
    ) ?? [];
  const finding = shown.find((item) => item.identity === selected) ?? shown[0];
  const sourceKey =
    review && finding ? `${commitOf(review, finding)}:${finding.path}` : "";

  useEffect(() => {
    if (!review || !finding || sourceKey === "" || sources[sourceKey]) {
      return;
    }
    const commit = commitOf(review, finding);
    if (commit === "" || finding.path === "") {
      setSources((all) => ({
        ...all,
        [sourceKey]: { error: "The finding names no file." },
      }));
      return;
    }
    setSources((all) => ({ ...all, [sourceKey]: {} }));
    getSource(commit, finding.path).then(
      (lines) => setSources((all) => ({ ...all, [sourceKey]: { lines } })),
      (error: unknown) => {
        if (isUnauthorized(error)) {
          onUnauthorized();
          return;
        }
        const message =
          error instanceof Error ? error.message : "the code cannot be read";
        setSources((all) => ({ ...all, [sourceKey]: { error: message } }));
      },
    );
  }, [review, finding, sourceKey, sources, onUnauthorized]);

  if (review === null) {
    return (
      <div className="stack">
        <h1 className="page-title">Findings</h1>
        <p className="muted">No review yet.</p>
        <div>
          <button type="button" className="button" onClick={onHome}>
            Go home
          </button>
        </div>
      </div>
    );
  }

  const result = outcome(review);
  const blocking = review.findings.filter((item) => item.blocking).length;
  const advisory = review.findings.length - blocking;
  const regressions = review.regressions ?? [];
  const present = severities.filter((severity) =>
    review.findings.some((item) => item.severity === severity),
  );
  const meta = [when, cost(review), joinNames(review.reviewers ?? [])].filter(
    (part) => part !== "",
  );

  const select = (item: Finding) => {
    setSelected(item.identity);
    if (window.matchMedia?.("(max-width: 899px)").matches) {
      window.requestAnimationFrame(() => heading.current?.focus());
    }
  };

  return (
    <div className="findings">
      <header className="findings-head">
        <div>
          <h1 className="page-title mono-title">
            {shortCommit(review.base)} → {shortCommit(review.head)}
          </h1>
          {meta.length > 0 && <p className="muted">{meta.join(" · ")}</p>}
        </div>
        <ul className="chips" aria-label="Summary">
          {review.ci === "blocked" && (
            <li className="chip chip-blocked">Blocked</li>
          )}
          {review.findings.length === 0 && (
            <li className={`chip tone-${result.tone}`}>{result.text}</li>
          )}
          {blocking > 0 && <li className="chip">{blocking} confirmed</li>}
          {advisory > 0 && <li className="chip">{advisory} advisory</li>}
          {regressions.length > 0 && (
            <li className="chip">
              {plural(
                regressions.length,
                "test regression",
                "test regressions",
              )}
            </li>
          )}
        </ul>
      </header>

      {!review.finished && (
        <section className="card card-warning" aria-label="Review stopped">
          <p className="strong">The review stopped before the end.</p>
          {review.failure && <p>{review.failure}</p>}
          {review.failure_hint && <Commands text={review.failure_hint} />}
        </section>
      )}

      <div className="findings-layout">
        <div className="findings-list">
          {present.length > 1 && (
            <div className="filters" role="group" aria-label="Severity">
              {(["all", ...present] as Filter[]).map((value) => (
                <button
                  key={value}
                  type="button"
                  className="filter"
                  aria-pressed={filter === value}
                  onClick={() => setFilter(value)}
                >
                  {value === "all"
                    ? "All"
                    : value.charAt(0).toUpperCase() + value.slice(1)}
                </button>
              ))}
            </div>
          )}
          {review.findings.length === 0 ? (
            <div className="empty">
              <p>No problem was found and confirmed.</p>
              <p className="muted">That does not prove the change correct.</p>
            </div>
          ) : (
            <ul className="finding-items" aria-label="Findings, by rank">
              {shown.map((item) => (
                <li key={item.identity}>
                  <button
                    type="button"
                    className="finding-item"
                    aria-current={item === finding ? "true" : undefined}
                    onClick={() => select(item)}
                  >
                    <span className={`badge badge-${item.severity}`}>
                      {severityLabel(item)}
                    </span>
                    <span className="finding-item-title">{item.title}</span>
                    <span className="mono small muted">{location(item)}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
          {regressions.length > 0 && (
            <div className="regressions">
              <h2 className="list-title">
                Tests that passed on base and fail on head
              </h2>
              <ul>
                {regressions.map((regression, index) => (
                  <li key={index} className="mono small tone-high">
                    {regression.test}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {(review.unfinished ?? []).length > 0 && (
            <div className="regressions">
              <h2 className="list-title">Reviewers that did not finish</h2>
              <ul>
                {(review.unfinished ?? []).map((text, index) => (
                  <li key={index} className="small tone-medium">
                    {text}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {(review.omitted ?? 0) > 0 && (
            <p className="muted small">
              {plural(
                review.omitted ?? 0,
                "more finding is",
                "more findings are",
              )}{" "}
              not listed.
            </p>
          )}
        </div>

        {finding && (
          <Detail
            review={review}
            finding={finding}
            source={sources[sourceKey]}
            heading={heading}
          />
        )}
        {/* The finding chat panel goes here, as a third column. */}
      </div>
    </div>
  );
}

interface DetailProps {
  review: Review;
  finding: Finding;
  source: SourceEntry | undefined;
  heading: RefObject<HTMLHeadingElement | null>;
}

function Detail({ review, finding, source, heading }: DetailProps) {
  const [showTest, setShowTest] = useState("");
  const checks = (review.model_checks ?? []).filter(
    (check) => check.finding === finding.identity,
  );
  const meta = [location(finding), origin(finding)];
  if (finding.side === "base") {
    meta.splice(1, 0, "removed lines");
  }
  if (finding.category) {
    meta.push(finding.category);
  }
  if (finding.reviewers && finding.reviewers.length > 0) {
    meta.push(`found by ${joinNames(finding.reviewers)}`);
  }
  return (
    <article className="finding-detail" aria-labelledby="finding-title">
      <div className="detail-title">
        <span className={`badge badge-${finding.severity}`}>
          {finding.severity.toUpperCase()}
        </span>
        <h2
          id="finding-title"
          className="finding-title"
          tabIndex={-1}
          ref={heading}
        >
          {finding.title}
        </h2>
      </div>
      <p className="muted">{meta.join(" · ")}</p>
      {!finding.blocking && (
        <p className="muted">
          Advisory: this finding does not block the change.
        </p>
      )}
      <p className="claim prewrap">{finding.claim}</p>

      <Code finding={finding} source={source} />

      <div className="detail-cards">
        {finding.fix && (
          <section className="card small-card" aria-labelledby="fix-title">
            <div className="card-head">
              <h3 id="fix-title" className="card-title">
                Suggested fix
              </h3>
              <CopyButton text={finding.fix} />
            </div>
            <p className="prewrap">{finding.fix}</p>
          </section>
        )}
        {checks.map((check, index) => (
          <section
            className="card small-card"
            key={`${check.path}-${index}`}
            aria-label="Proof"
          >
            <h3 className="card-title">Proof</h3>
            <p>
              <span className="tone-ok">
                <CheckIcon />
              </span>{" "}
              {check.tests.join(", ") || check.path}, written by the checker,{" "}
              {proofText(check.status)}.
            </p>
            <div>
              <button
                type="button"
                className="link-button"
                aria-expanded={showTest === check.path}
                onClick={() =>
                  setShowTest(showTest === check.path ? "" : check.path)
                }
              >
                {showTest === check.path ? "Hide test" : "View test"}
              </button>
            </div>
            {showTest === check.path && (
              <div className="code">
                <div className="code-head">
                  <span className="mono">{check.path}</span>
                  <CopyButton text={check.content} />
                </div>
                <pre className="code-block">{check.content}</pre>
              </div>
            )}
          </section>
        ))}
        {finding.also_reported_as && finding.also_reported_as.length > 0 && (
          <section className="card small-card" aria-labelledby="also-title">
            <h3 id="also-title" className="card-title">
              Also reported as
            </h3>
            <ul className="plain-list">
              {finding.also_reported_as.map((text, index) => (
                <li key={index}>{text}</li>
              ))}
            </ul>
          </section>
        )}
      </div>
      <p className="muted small">
        Check the fix against the source before you apply it. Open Trestle never
        edits your files.
      </p>
    </article>
  );
}

function Code({
  finding,
  source,
}: {
  finding: Finding;
  source: SourceEntry | undefined;
}) {
  const first = finding.start_line;
  const last = lastLine(finding);
  let body;
  if (first < 1) {
    body = <p className="code-note muted">The finding names no lines.</p>;
  } else if (source?.error !== undefined) {
    body = (
      <p className="code-note muted">
        The code cannot be shown: {source.error}
      </p>
    );
  } else if (source?.lines === undefined) {
    body = <p className="code-note muted">Reading the code…</p>;
  } else {
    const lines = source.lines;
    const start = Math.max(first - context, 1);
    const end = Math.min(last + context, lines.length);
    const numbers: number[] = [];
    for (let number = start; number <= end; number++) {
      numbers.push(number);
    }
    body =
      numbers.length === 0 ? (
        <p className="code-note muted">The file has no line {first}.</p>
      ) : (
        <div
          className="code-scroll"
          tabIndex={0}
          role="region"
          aria-label={`Code of ${finding.path}`}
        >
          <div className="code-lines">
            {numbers.map((number) => {
              const hit = number >= first && number <= last;
              return (
                <div
                  key={number}
                  className={hit ? "code-line is-hit" : "code-line"}
                  data-line={number}
                >
                  <span className="code-number">{number}</span>
                  <span className="code-text">{lines[number - 1]}</span>
                </div>
              );
            })}
          </div>
        </div>
      );
  }
  return (
    <section className="code" aria-label="Code">
      <div className="code-head">
        <span className="mono">{finding.path}</span>
        <span>
          {finding.side === "base" ? "Base, before the change" : "Head"} ·{" "}
          {first === last ? "line" : "lines"} {first}
          {last > first ? `-${last}` : ""} highlighted
        </span>
      </div>
      {body}
    </section>
  );
}
