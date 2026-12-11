import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import {
  errorText,
  getBrief,
  getSource,
  ignoreFinding,
  isUnauthorized,
  maxIgnoreReasonBytes,
  reopenFinding,
  saveLearning,
} from "./api";
import { Chat } from "./Chat";
import {
  commitOf,
  cost,
  joinNames,
  lastLine,
  location,
  origin,
  plural,
  proofBase,
  severityName,
  shortCommit,
} from "./format";
import { ArrowLeftIcon, CheckIcon, MarkOutline, RunningIcon } from "./Icons";
import {
  BriefButtons,
  Commands,
  CopyButton,
  SeverityBadge,
  Skeleton,
  VerdictBanner,
} from "./parts";
import { chatOf, type Talk } from "./turns";
import type {
  CarriedFinding,
  Discussion,
  Finding,
  Home,
  LearningRequest,
  Review,
  Turn,
} from "./types";

// context is how many lines show around a finding's lines.
const context = 3;

// Below this width the list and the detail are one drill-down.
const drillQuery = "(max-width: 1023px)";

// Below this width the discussion takes the place of the finding.
const chatQuery = "(max-width: 1199px)";

const severities = ["critical", "high", "medium", "low", "hint"] as const;
// The all and severity filters list the findings you did not ignore; the
// ignored filter lists the ones you did.
type Filter = "all" | "ignored" | (typeof severities)[number];

// riskTones colors a risk rating; low keeps the muted caption.
const riskTones: Record<string, string> = {
  critical: "tone-high",
  high: "tone-high",
  medium: "tone-medium",
};

interface SourceEntry {
  lines?: string[];
  error?: string;
}

// Shown is the review on this screen; recordId is empty when it was not
// saved, and discussions are the ones kept when it was opened.
export interface Shown {
  review: Review;
  recordId: string;
  discussions: Discussion[];
  when: string;
  title: string;
}

// Target is a finding to show, or its discussion.
export interface Target {
  finding: string;
  chat: boolean;
}

interface Props {
  shown: Shown | null;
  target: Target | null;
  home: Home | null;
  talk: Talk;
  onOpenTurn: (turn: Turn) => void;
  onHome: () => void;
  onUnauthorized: () => void;
  // onIgnored follows an ignore or a reopen, so the history reads it.
  onIgnored: () => void;
}

export function typing(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    (target.isContentEditable ||
      target.matches("input:not([type='checkbox']), textarea, select"))
  );
}

// CarriedSection is one list of the findings carried from your last review
// of the branch.
interface CarriedSection {
  id: string;
  title: string;
  note: string;
  findings: CarriedFinding[];
}

// carriedSections are the findings carried from your last review of the
// branch: those still open since it, those not rechecked and those no longer
// found.
function carriedSections(review: Review): CarriedSection[] {
  const carried = review.carried ?? [];
  const sections: CarriedSection[] = [
    {
      id: "carried-open",
      title: `Still open since ${shortCommit(review.since ?? "")}`,
      note: "Carried from your last review of the branch; they count as if found now.",
      findings: carried.filter(
        (item) => item.state === "open" || item.state === "ignored",
      ),
    },
    {
      id: "carried-not-rechecked",
      title: "Not rechecked",
      note: "The commits since changed or deleted their lines and the checker did not confirm or rule them out, so they count as if found now; yu review --branch checks them again.",
      findings: carried.filter((item) => item.state === "not_rechecked"),
    },
    {
      id: "carried-no-longer-found",
      title: "No longer found",
      note: "The commits since changed or deleted their lines and the checker did not find them when it looked again, so they do not count. That is not proof they are fixed.",
      findings: carried.filter((item) => item.state === "no_longer_found"),
    },
  ];
  return sections.filter((section) => section.findings.length > 0);
}

function narrow(query = drillQuery): boolean {
  return window.matchMedia?.(query).matches ?? false;
}

export function Findings({
  shown: opened,
  target,
  home,
  talk,
  onOpenTurn,
  onHome,
  onUnauthorized,
  onIgnored,
}: Props) {
  const openedReview = opened?.review ?? null;
  const title = opened?.title ?? "";
  const when = opened?.when ?? "";
  const recordId = opened?.recordId ?? "";
  const [filter, setFilter] = useState<Filter>("all");
  const [selected, setSelected] = useState("");
  const [drilled, setDrilled] = useState(false);
  const [chatting, setChatting] = useState(false);
  const [sources, setSources] = useState<Record<string, SourceEntry>>({});
  // changed holds the ignores made on this screen, by key: the reason, or
  // null for a finding reopened.
  const [changed, setChanged] = useState<Record<string, string | null>>({});
  const [notice, setNotice] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const list = useRef<HTMLUListElement>(null);

  const review = useMemo(
    () =>
      openedReview === null
        ? null
        : {
            ...openedReview,
            findings: openedReview.findings.map((item) => {
              const reason = item.key ? changed[item.key] : undefined;
              return reason === undefined
                ? item
                : {
                    ...item,
                    ignored: reason !== null,
                    ignore_reason: reason ?? undefined,
                  };
            }),
          },
    [openedReview, changed],
  );

  useEffect(() => {
    setFilter("all");
    setNotice("");
    setSelected(target?.finding ?? "");
    setDrilled(target !== null);
    setChatting(target?.chat ?? false);
    if (target && !target.chat) {
      if (narrow()) {
        window.requestAnimationFrame(() => heading.current?.focus());
      } else {
        focusItem(target.finding);
      }
    }
  }, [openedReview, target]);

  const ignored = review?.findings.filter((item) => item.ignored) ?? [];
  const active = filter === "ignored" && ignored.length === 0 ? "all" : filter;
  const shown =
    active === "ignored"
      ? ignored
      : (review?.findings.filter(
          (finding) =>
            !finding.ignored &&
            (active === "all" || finding.severity === active),
        ) ?? []);
  const finding = shown.find((item) => item.identity === selected) ?? shown[0];
  const sourceKey =
    review && finding ? `${commitOf(review, finding)}:${finding.path}` : "";

  const kept = [
    opened?.discussions ?? [],
    home?.history.find((record) => record.id === recordId)?.discussions ?? [],
  ];
  const chatAbout = (item: Finding) =>
    chatOf(recordId, item.identity, kept, talk.turns);

  useEffect(() => {
    if (!review || !finding || sourceKey === "" || sources[sourceKey]) {
      return;
    }
    const commit = commitOf(review, finding);
    if (commit === "" || finding.path === "") {
      setSources((all) => ({
        ...all,
        [sourceKey]: { error: "This finding does not point to a file." },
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

  const focusItem = (identity: string) => {
    window.requestAnimationFrame(() =>
      Array.from(
        list.current?.querySelectorAll<HTMLButtonElement>("[data-identity]") ??
          [],
      )
        .find((item) => item.dataset.identity === identity)
        ?.focus(),
    );
  };

  // brief reads the brief of a finding, or of the whole review.
  const brief = async (identity = "") => {
    try {
      return await getBrief(recordId, identity);
    } catch (error) {
      if (isUnauthorized(error)) {
        onUnauthorized();
      }
      throw error;
    }
  };

  // keepLearning saves text you wrote in a discussion as a learning.
  const keepLearning = async (request: LearningRequest) => {
    try {
      return await saveLearning(request);
    } catch (error) {
      if (isUnauthorized(error)) {
        onUnauthorized();
      }
      throw error;
    }
  };

  // changeIgnore ignores a finding for reason, or reopens it for null.
  const changeIgnore = async (item: Finding, reason: string | null) => {
    const key = item.key ?? "";
    try {
      if (reason === null) {
        await reopenFinding(key);
      } else {
        await ignoreFinding(key, reason);
      }
    } catch (error) {
      if (isUnauthorized(error)) {
        onUnauthorized();
      }
      throw error;
    }
    setChanged((all) => ({
      ...all,
      [key]: reason === null ? null : reason.trim().split(/\s+/).join(" "),
    }));
    setNotice(
      reason === null
        ? `${key} reopened. Later reviews report it again.`
        : `${key} ignored. Later reviews list it apart and never block on it.`,
    );
    onIgnored();
  };

  const select = (item: Finding) => {
    setSelected(item.identity);
    setDrilled(true);
    setChatting(false);
    if (narrow()) {
      window.requestAnimationFrame(() => heading.current?.focus());
    }
  };

  const back = () => {
    setDrilled(false);
    if (finding) {
      focusItem(finding.identity);
    }
  };

  const closeChat = () => {
    setChatting(false);
    window.requestAnimationFrame(() => heading.current?.focus());
  };

  // J and K, or the arrow keys in the list, move between findings; Escape
  // goes back from a discussion to its finding, and from there to the list.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (
        event.defaultPrevented ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        typing(event.target)
      ) {
        return;
      }
      if (event.key === "Escape" && chatting && narrow(chatQuery)) {
        event.preventDefault();
        closeChat();
        return;
      }
      if (event.key === "Escape" && drilled && narrow()) {
        event.preventDefault();
        back();
        return;
      }
      const inList =
        event.target instanceof Node &&
        (list.current?.contains(event.target) ?? false);
      const step =
        event.key === "j" || (inList && event.key === "ArrowDown")
          ? 1
          : event.key === "k" || (inList && event.key === "ArrowUp")
            ? -1
            : 0;
      if (step === 0 || shown.length === 0 || !finding) {
        return;
      }
      event.preventDefault();
      const index = shown.indexOf(finding);
      const next = shown[Math.min(Math.max(index + step, 0), shown.length - 1)];
      if (next) {
        setSelected(next.identity);
        setChatting(false);
        if (inList || !narrow()) {
          focusItem(next.identity);
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  if (review === null) {
    return (
      <div className="page">
        <h1 className="title" data-align="page">
          Reviews
        </h1>
        <div className="empty-state" data-align="page">
          <MarkOutline />
          <p className="headline">No review yet</p>
          <p className="muted">
            The findings of your reviews show up here, next to their code.
          </p>
          <div>
            <button type="button" className="button" onClick={onHome}>
              Go to Home
            </button>
          </div>
        </div>
      </div>
    );
  }

  const regressions = review.regressions ?? [];
  const unfinished = review.unfinished ?? [];
  const reported = review.findings.filter((item) => !item.ignored);
  const excluded = review.excluded ?? [];
  const readingOrder = review.reading_order ?? [];
  const readingMore = review.reading_order_more ?? 0;
  const present = severities.filter((severity) =>
    reported.some((item) => item.severity === severity),
  );
  // A finding you ignored never blocks; with no other finding blocking the
  // verdict is advisory, as a review that ran with the ignores is.
  const blocked =
    review.ci === "blocked" &&
    (regressions.length > 0 || reported.some((item) => item.blocking));
  const verdictOf = {
    ...review,
    findings: review.findings.map((item) =>
      item.ignored ? { ...item, blocking: false } : item,
    ),
    ci: review.ci === "blocked" && !blocked ? "inconclusive" : review.ci,
  };
  const meta = [title !== "" ? when : "", cost(review)].filter(
    (part) => part !== "",
  );
  const heading1 =
    title !== ""
      ? title
      : `Review from ${when.replace(/^(Today|Yesterday)/, (day) => day.toLowerCase()) || "the history"}`;

  const chat = finding && chatAbout(finding);
  const layout = [
    "findings-layout",
    drilled ? "is-drilled" : "",
    chatting ? "is-chatting" : "",
  ];

  const extras = (
    <>
      {readingOrder.length > 0 && (
        <section className="list-section" aria-labelledby="reading-order-title">
          <h2
            id="reading-order-title"
            className="label muted"
            data-align="findings"
          >
            Read the files in this order
          </h2>
          <ol>
            {readingOrder.map((path, index) => (
              <li key={index} className="mono-small">
                <span className="muted">{index + 1}.</span> {path}
              </li>
            ))}
          </ol>
          {readingMore > 0 && (
            <p className="caption muted">
              Then {plural(readingMore, "more file", "more files")}.
            </p>
          )}
        </section>
      )}
      {regressions.length > 0 && (
        <section className="list-section" aria-labelledby="regressions-title">
          <h2
            id="regressions-title"
            className="label muted"
            data-align="findings"
          >
            Tests that passed on base and fail on head
          </h2>
          <ul>
            {regressions.map((regression, index) => (
              <li key={index} className="mono-small tone-high">
                {regression.test}
              </li>
            ))}
          </ul>
        </section>
      )}
      {unfinished.length > 0 && (
        <section className="list-section" aria-labelledby="unfinished-title">
          <h2
            id="unfinished-title"
            className="label muted"
            data-align="findings"
          >
            Reviewers that did not finish
          </h2>
          <ul>
            {unfinished.map((text, index) => (
              <li key={index} className="caption tone-medium">
                {text}
              </li>
            ))}
          </ul>
        </section>
      )}
      {(review.omitted ?? 0) > 0 && (
        <p className="caption muted list-section">
          {plural(review.omitted ?? 0, "source item was", "source items were")}{" "}
          left out of the review.
        </p>
      )}
      {carriedSections(review).map((section) => (
        <section
          key={section.id}
          className="list-section"
          aria-labelledby={`${section.id}-title`}
        >
          <h2
            id={`${section.id}-title`}
            className="label muted"
            data-align="findings"
          >
            {section.title}
          </h2>
          <p className="caption muted">{section.note}</p>
          <ul>
            {section.findings.map((item) => (
              <li key={item.key} className="caption">
                {severityName(item.severity)}: {item.title}{" "}
                <span className="mono-small">
                  {item.path}:{item.start_line}-{item.end_line}
                </span>{" "}
                <span className="muted">
                  {item.key}
                  {item.state === "ignored" && " · ignored by you"}
                  {item.pre_existing && " · pre-existing"}
                </span>
              </li>
            ))}
          </ul>
        </section>
      ))}
      {(review.carried_not_listed ?? 0) > 0 && (
        <p className="caption muted list-section">
          {plural(
            review.carried_not_listed ?? 0,
            "more carried finding is",
            "more carried findings are",
          )}{" "}
          not listed; yu findings lists them.
        </p>
      )}
      {review.recheck && (
        <p className="caption muted list-section">{review.recheck}</p>
      )}
      {(excluded.length > 0 || (review.excluded_not_listed ?? 0) > 0) && (
        <section className="list-section" aria-labelledby="excluded-title">
          <h2 id="excluded-title" className="label muted" data-align="findings">
            Not reviewed: excluded by .da-yu/config.yaml
          </h2>
          <ul>
            {excluded.map((file) => (
              <li key={file.path} className="caption">
                <span className="mono-small">{file.path}</span>{" "}
                <span className="muted">({file.glob})</span>
              </li>
            ))}
            {(review.excluded_not_listed ?? 0) > 0 && (
              <li className="caption muted">
                {review.excluded_not_listed} more
              </li>
            )}
          </ul>
        </section>
      )}
    </>
  );

  return (
    <div className={chatting ? "findings is-chatting" : "findings"}>
      <header className="findings-head">
        <div className="findings-title">
          <h1 className="title" data-align="findings">
            {heading1}
          </h1>
          <p className="muted findings-meta" data-align="findings">
            <span className="mono-small">
              {shortCommit(review.base)} → {shortCommit(review.head)}
            </span>
            {meta.length > 0 && <span> · {meta.join(" · ")}</span>}
          </p>
        </div>
        <VerdictBanner review={verdictOf} align="findings" />
        {review.risk && (
          <section aria-label="Risk">
            <p
              className={`caption ${riskTones[review.risk.level] ?? "muted"}`}
              data-align="findings"
            >
              {review.risk.summary}
            </p>
          </section>
        )}
        {recordId !== "" && (
          <div className="pills" data-align="findings">
            <BriefButtons
              label="Copy brief"
              onBrief={() => brief()}
              download={`da-yu-brief-${recordId}.md`}
            />
          </div>
        )}
        {!review.finished && (
          <section
            className="callout tone-box-medium"
            aria-label="Review stopped"
          >
            <p className="callout-title">
              The review stopped before it finished.
            </p>
            {review.failure && <p>{review.failure}</p>}
            {review.failure_hint && <Commands text={review.failure_hint} />}
          </section>
        )}
      </header>

      {review.findings.length === 0 ? (
        <div className="findings-empty">
          <div className="empty-state">
            <span className="empty-check">
              <CheckIcon />
            </span>
            <p className="headline">No findings to show</p>
            <p className="muted">
              The reviewers found nothing that the checker could confirm.
            </p>
          </div>
          {extras}
        </div>
      ) : (
        <div className={layout.filter((name) => name !== "").join(" ")}>
          <div className="findings-list">
            {(present.length > 1 || ignored.length > 0) && (
              <div className="segmented" role="group" aria-label="Severity">
                {(
                  [
                    "all",
                    ...(present.length > 1 ? present : []),
                    ...(ignored.length > 0 ? ["ignored"] : []),
                  ] as Filter[]
                ).map((value) => (
                  <button
                    key={value}
                    type="button"
                    className="segment"
                    aria-pressed={active === value}
                    onClick={() => setFilter(value)}
                  >
                    {value === "all"
                      ? "All"
                      : value === "ignored"
                        ? `Ignored (${ignored.length})`
                        : severityName(value)}
                  </button>
                ))}
              </div>
            )}
            {notice !== "" && (
              <p className="caption muted" role="status">
                {notice}
              </p>
            )}
            <ul
              className="finding-items"
              aria-label="Findings, by rank"
              ref={list}
            >
              {shown.map((item) => (
                <li key={item.identity}>
                  <button
                    type="button"
                    className="finding-item"
                    data-identity={item.identity}
                    aria-current={item === finding ? "true" : undefined}
                    onClick={() => select(item)}
                  >
                    <SeverityBadge
                      finding={item}
                      withdrawn={chatAbout(item).withdrawn}
                    />
                    <span className="finding-item-title" data-align="findings">
                      {item.title}
                    </span>
                    <span className="mono-small muted">{location(item)}</span>
                  </button>
                </li>
              ))}
            </ul>
            {extras}
            <p className="caption muted keys">
              <kbd>J</kbd> and <kbd>K</kbd> move between findings.
            </p>
          </div>

          {finding && chat && (
            <Detail
              key={finding.identity}
              review={review}
              finding={finding}
              withdrawn={chat.withdrawn}
              discuss={
                <button
                  type="button"
                  className="button chat-open"
                  onClick={() => setChatting(true)}
                >
                  {chat.pending && <RunningIcon />}
                  {chat.pending
                    ? "The checker is answering"
                    : chat.turns.length > 0
                      ? `Discussion: ${plural(chat.turns.length, "message", "messages")}`
                      : "Discuss this finding"}
                </button>
              }
              source={sources[sourceKey]}
              heading={heading}
              onBrief={
                recordId !== "" ? () => brief(finding.identity) : undefined
              }
              onIgnore={(reason) => changeIgnore(finding, reason)}
              onBack={back}
            />
          )}

          {finding && chat && (
            <div className="findings-aside">
              <Chat
                key={`${recordId}:${finding.identity}`}
                recordId={recordId}
                finding={finding}
                chat={chat}
                home={home}
                talk={talk}
                open={chatting}
                onBack={closeChat}
                onOpenTurn={onOpenTurn}
                onSaveLearning={keepLearning}
              />
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function About({ finding }: { finding: Finding }) {
  const reviewers = finding.reviewers ?? [];
  const also = finding.also_reported_as ?? [];
  if (reviewers.length === 0 && !finding.category && also.length === 0) {
    return null;
  }
  return (
    <section
      className="detail-section about"
      aria-label="About this finding"
      data-align="detail"
    >
      <dl>
        {reviewers.length > 0 && (
          <div>
            <dt>Found by</dt>
            <dd>{joinNames(reviewers)}</dd>
          </div>
        )}
        {finding.category && (
          <div>
            <dt>Category</dt>
            <dd>{finding.category}</dd>
          </div>
        )}
        {also.length > 0 && (
          <div>
            <dt>Also reported as</dt>
            <dd>
              <ul className="plain-list">
                {also.map((text, index) => (
                  <li key={index}>{text}</li>
                ))}
              </ul>
            </dd>
          </div>
        )}
      </dl>
    </section>
  );
}

interface DetailProps {
  review: Review;
  finding: Finding;
  withdrawn: boolean;
  discuss: ReactNode;
  source: SourceEntry | undefined;
  heading: RefObject<HTMLHeadingElement | null>;
  // onBrief reads the finding's brief, and is unset for a review that was
  // not saved.
  onBrief: (() => Promise<string>) | undefined;
  // onIgnore ignores the finding for reason, or reopens it for null.
  onIgnore: (reason: string | null) => Promise<void>;
  onBack: () => void;
}

function Detail({
  review,
  finding,
  withdrawn,
  discuss,
  source,
  heading,
  onBrief,
  onIgnore,
  onBack,
}: DetailProps) {
  const [showTest, setShowTest] = useState("");
  const checks = (review.model_checks ?? []).filter(
    (check) => check.finding === finding.identity,
  );
  const where = [origin(finding)];
  if (finding.side === "base") {
    where.unshift("removed lines");
  }
  return (
    <article className="finding-detail" aria-labelledby="finding-title">
      <button type="button" className="back-link drill-back" onClick={onBack}>
        <ArrowLeftIcon />
        All findings
      </button>
      <div className="detail-head" data-align="detail">
        <SeverityBadge finding={finding} withdrawn={withdrawn} />
        <h2 id="finding-title" className="title-2" tabIndex={-1} ref={heading}>
          {finding.title}
        </h2>
        <p className="muted">
          <span className="mono-small">{location(finding)}</span>
          <span> · {where.join(", ")}</span>
        </p>
        {discuss}
        {onBrief && (
          <div className="pills">
            <BriefButtons label="Copy for coding agent" onBrief={onBrief} />
          </div>
        )}
      </div>
      {finding.resembles_ignored && !finding.ignored && (
        <p className="caption muted" data-align="detail">
          Resembles the ignored finding {finding.resembles_ignored}, but not
          closely enough for the ignore to hold, so it is reported.
        </p>
      )}
      {(finding.severity_note ||
        finding.severity_reason ||
        (finding.proposed_severity &&
          finding.proposed_severity !== finding.severity)) && (
        <p className="caption muted" data-align="detail">
          {finding.severity_note && (
            <span>
              {finding.severity_note.charAt(0).toUpperCase() +
                finding.severity_note.slice(1)}
              .{" "}
            </span>
          )}
          {finding.severity_reason && (
            <span className="prewrap">
              Reason the checker gave for its level: {finding.severity_reason}
            </span>
          )}
          {finding.proposed_severity &&
            finding.proposed_severity !== finding.severity && (
              <span> The finder proposed {finding.proposed_severity}.</span>
            )}
        </p>
      )}
      <IgnoreControl finding={finding} onIgnore={onIgnore} />
      <p className="claim prewrap" data-align="detail">
        {finding.claim}
      </p>

      <Code finding={finding} source={source} />

      {finding.fix && (
        <section
          className="detail-section"
          aria-labelledby="fix-title"
          data-align="detail"
        >
          <div className="section-head">
            <h3 id="fix-title" className="label">
              Suggested fix
            </h3>
            <CopyButton text={finding.fix} />
          </div>
          <p className="prewrap">{finding.fix}</p>
        </section>
      )}

      {checks.map((check, index) => {
        const id = `proof-title-${index}`;
        const open = showTest === check.path;
        return (
          <section
            className="detail-section"
            key={`${check.path}-${index}`}
            aria-labelledby={id}
            data-align="detail"
          >
            <h3 id={id} className="label">
              Proved by a test
            </h3>
            <div className="proof">
              <code className="mono-small proof-name">
                {check.tests.join(", ") || check.path}
              </code>
              <span className="pills">
                <span className="pill pill-ok">
                  Base: {proofBase(check.status)}
                </span>
                <span className="pill pill-high">Head: Fails</span>
              </span>
            </div>
            <p className="caption muted">
              Written by the checker for this finding.
            </p>
            <div>
              <button
                type="button"
                className="link-button"
                aria-expanded={open}
                onClick={() => setShowTest(open ? "" : check.path)}
              >
                {open ? "Hide the test" : "Show the test"}
              </button>
            </div>
            {open && (
              <div className="code">
                <div className="code-head">
                  <span className="mono-small">{check.path}</span>
                  <CopyButton text={check.content} />
                </div>
                <pre
                  className="code-block"
                  tabIndex={0}
                  role="region"
                  aria-label={`Test ${check.path}`}
                >
                  {check.content}
                </pre>
              </div>
            )}
          </section>
        );
      })}

      <About finding={finding} />

      <p className="caption muted" data-align="detail">
        Check the fix against the source before you apply it. Da Yu never edits
        your files.
      </p>
    </article>
  );
}

// IgnoreControl ignores a finding with a reason, or reopens one you ignored.
// A finding without a key cannot be ignored.
function IgnoreControl({
  finding,
  onIgnore,
}: {
  finding: Finding;
  onIgnore: (reason: string | null) => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (!finding.key) {
    return null;
  }
  if (finding.side === "base") {
    return (
      <p className="caption muted" data-align="detail">
        This finding is on removed lines, which later reviews cannot follow, so
        it cannot be ignored.
      </p>
    );
  }
  const change = async (value: string | null) => {
    setBusy(true);
    setError("");
    try {
      await onIgnore(value);
      setOpen(false);
      setReason("");
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  };
  const problem = error !== "" && (
    <p className="caption tone-high" role="alert">
      {error}
    </p>
  );
  if (finding.ignored) {
    return (
      <section
        className="detail-section"
        aria-label="Ignored by you"
        data-align="detail"
      >
        <p className="prewrap">Ignored by you: {finding.ignore_reason}</p>
        <p className="caption muted">
          It never blocks CI. Reopen it and later reviews report it again.
        </p>
        <div>
          <button
            type="button"
            className="button"
            disabled={busy}
            onClick={() => void change(null)}
          >
            Reopen
          </button>
        </div>
        {problem}
      </section>
    );
  }
  if (!open) {
    return (
      <div className="pills" data-align="detail">
        <button type="button" className="button" onClick={() => setOpen(true)}>
          Ignore
        </button>
      </div>
    );
  }
  const bytes = new TextEncoder().encode(reason).length;
  const ready = reason.trim() !== "" && bytes <= maxIgnoreReasonBytes;
  return (
    <form
      className="detail-section"
      aria-label="Ignore this finding"
      data-align="detail"
      onSubmit={(event) => {
        event.preventDefault();
        if (ready) {
          void change(reason);
        }
      }}
    >
      <label htmlFor="ignore-reason" className="label">
        Why ignore it?
      </label>
      <input
        id="ignore-reason"
        className="input"
        type="text"
        autoComplete="off"
        value={reason}
        aria-describedby="ignore-reason-help"
        onChange={(event) => setReason(event.target.value)}
      />
      <p id="ignore-reason-help" className="caption muted">
        {bytes} of {maxIgnoreReasonBytes} bytes. Kept on this computer only and
        never sent to a model. Later reviews list the finding apart and never
        block on it, unless it is reported at a higher severity.
      </p>
      <div className="pills">
        <button type="submit" className="button" disabled={busy || !ready}>
          Ignore
        </button>
        <button
          type="button"
          className="link-button"
          onClick={() => {
            setOpen(false);
            setReason("");
          }}
        >
          Cancel
        </button>
      </div>
      {problem}
    </form>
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
    body = (
      <p className="code-note muted">
        This finding does not point to specific lines.
      </p>
    );
  } else if (source?.error !== undefined) {
    body = (
      <p className="code-note muted">
        The code cannot be shown: {source.error}
      </p>
    );
  } else if (source?.lines === undefined) {
    body = (
      <div className="code-note">
        <Skeleton label="Reading the code…" lines={4} />
      </div>
    );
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
    <section className="code" aria-label="Code" data-align="detail">
      <div className="code-head">
        <span className="mono-small">{finding.path}</span>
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
