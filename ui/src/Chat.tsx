import { useEffect, useId, useRef, useState } from "react";
import { errorText, maxLearningBytes } from "./api";
import {
  duration,
  fileGlob,
  learningScope,
  modifierName,
  sentence,
} from "./format";
import {
  AlertIcon,
  ArrowLeftIcon,
  CheckIcon,
  DashIcon,
  RunningIcon,
} from "./Icons";
import { Commands } from "./parts";
import { useNow } from "./ReviewProgress";
import {
  chatKey,
  maxMessageBytes,
  messageBytes,
  type Chat as Discussion,
  type ChatTurn,
  type Talk,
} from "./turns";
import type {
  DiscussionTurn,
  Finding,
  Home,
  Learning,
  LearningRequest,
  Turn,
} from "./types";

interface Props {
  recordId: string;
  finding: Finding;
  chat: Discussion;
  home: Home | null;
  talk: Talk;
  // open is set when the discussion takes the place of the finding.
  open: boolean;
  onBack: () => void;
  onOpenTurn: (turn: Turn) => void;
  onSaveLearning: (request: LearningRequest) => Promise<Learning>;
}

const verdicts = {
  stands: {
    tone: "medium",
    icon: <AlertIcon />,
    text: "The finding stands: the checker still confirms it.",
  },
  withdrawn: {
    tone: "ok",
    icon: <CheckIcon />,
    text: "Withdrawn: the checker no longer confirms it. The review's result stays as it was.",
  },
  unclear: {
    tone: "muted",
    icon: <DashIcon />,
    text: "Unclear: the checker could not tell from the source whether it holds.",
  },
};

// turnCost says what a turn cost and whether that is known.
function turnCost(turn: DiscussionTurn): string {
  const amount = `$${(Math.ceil(turn.cost_micro_usd / 1e4) / 100).toFixed(2)}`;
  return turn.cost_known
    ? `Cost ${amount}`
    : `Cost unknown: the provider did not report it, so up to ${amount} is counted`;
}

function Asked({ message, recheck }: { message: string; recheck: boolean }) {
  return (
    <div className="chat-asked">
      <p className="caption">{recheck ? "You · re-check" : "You"}</p>
      <p className="chat-message prewrap">{message}</p>
    </div>
  );
}

type Scope = "file" | "pattern" | "repository";

// SaveLearning keeps a message you sent, as you edit it, as a learning for
// the finding's file, a path pattern or the whole repository.
function SaveLearning({
  message,
  path,
  onSave,
}: {
  message: string;
  path: string;
  onSave: (text: string, paths: string[]) => Promise<Learning>;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [scope, setScope] = useState<Scope>("file");
  const [pattern, setPattern] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  const bytes = new TextEncoder().encode(text.trim()).length;
  const ready =
    text.trim() !== "" &&
    bytes <= maxLearningBytes &&
    (scope !== "pattern" || pattern.trim() !== "");
  const save = async () => {
    setBusy(true);
    setError("");
    const paths = {
      file: [fileGlob(path)],
      pattern: [pattern.trim()],
      repository: [],
    }[scope];
    try {
      const learning = await onSave(text, paths);
      setSaved(
        `Saved as ${learning.id} for ${learningScope(learning.paths)}. yu learn edit ${learning.id} changes it.`,
      );
      setOpen(false);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  };
  if (!open) {
    return (
      <div className="pills">
        <button
          type="button"
          className="link-button"
          onClick={() => {
            setText(message);
            setScope("file");
            setPattern("");
            setError("");
            setSaved("");
            setOpen(true);
          }}
        >
          Save as learning
        </button>
        {saved !== "" && (
          <span className="caption" role="status">
            {saved}
          </span>
        )}
      </div>
    );
  }
  const scopes: { value: Scope; name: string; detail: string }[] = [
    { value: "file", name: "This file", detail: path },
    {
      value: "pattern",
      name: "A path pattern",
      detail: "Such as internal/** or *.go",
    },
    { value: "repository", name: "The whole repository", detail: "" },
  ];
  return (
    <form
      className="detail-section"
      aria-label="Save as learning"
      onSubmit={(event) => {
        event.preventDefault();
        if (ready && !busy) {
          void save();
        }
      }}
    >
      <label htmlFor={`${id}-text`} className="label">
        Learning
      </label>
      <textarea
        id={`${id}-text`}
        className="note"
        rows={3}
        value={text}
        aria-describedby={`${id}-help`}
        aria-invalid={bytes > maxLearningBytes || undefined}
        onChange={(event) => setText(event.target.value)}
      />
      <p id={`${id}-help`} className="caption muted">
        {bytes} of {maxLearningBytes} bytes. A secret in it is masked before it
        is kept. Later reviews give it to the finder, never to the checker.
      </p>
      <fieldset className="kind-group">
        <legend className="label">Where it applies</legend>
        <div className="options">
          {scopes.map((row) => (
            <label key={row.value} className="option">
              <input
                type="radio"
                name={`${id}-scope`}
                checked={scope === row.value}
                onChange={() => setScope(row.value)}
              />
              <span className="option-text">
                <span className="strong">{row.name}</span>
                {row.detail !== "" && (
                  <span className="caption">{row.detail}</span>
                )}
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      {scope === "pattern" && (
        <div className="field">
          <label htmlFor={`${id}-pattern`} className="label">
            Path pattern
          </label>
          <input
            id={`${id}-pattern`}
            className="input"
            type="text"
            autoComplete="off"
            spellCheck={false}
            placeholder="internal/**"
            value={pattern}
            onChange={(event) => setPattern(event.target.value)}
          />
        </div>
      )}
      <div className="pills">
        <button type="submit" className="button" disabled={busy || !ready}>
          Save
        </button>
        <button
          type="button"
          className="link-button"
          onClick={() => setOpen(false)}
        >
          Cancel
        </button>
      </div>
      {error !== "" && (
        <p className="caption tone-high" role="alert">
          {sentence(error)}
        </p>
      )}
    </form>
  );
}

function Answered({ turn }: { turn: ChatTurn }) {
  const verdict = verdicts[turn.verdict] ?? verdicts.unclear;
  return (
    <div className="chat-answer">
      <p className="caption">Checker</p>
      <p className="prewrap">{turn.answer}</p>
      <p className={`chat-verdict tone-${verdict.tone}`}>
        {verdict.icon}
        <span>{verdict.text}</span>
      </p>
      <p className="caption">{turnCost(turn)}</p>
      {!turn.kept && (
        <p className="chat-verdict tone-medium">
          <AlertIcon />
          <span>Not kept in the review history</span>
        </p>
      )}
    </div>
  );
}

function Waiting({ turn }: { turn: Turn }) {
  const now = useNow(true);
  const seconds = Math.max((now - Date.parse(turn.started_at)) / 1000, 0);
  let state = turn.request.recheck ? "Checking again" : "Answering";
  if (turn.stopping) {
    state = "Stopping";
  }
  return (
    <div className="chat-answer">
      <p className="caption">Checker</p>
      <p className="chat-verdict tone-muted">
        <RunningIcon />
        <span>{state}</span>
        <span className="numeric" aria-hidden="true">
          {duration(seconds)}
        </span>
      </p>
    </div>
  );
}

// Chat is the discussion of a finding with the checker. Messages and answers
// show as plain text.
export function Chat({
  recordId,
  finding,
  chat,
  home,
  talk,
  open,
  onBack,
  onOpenTurn,
  onSaveLearning,
}: Props) {
  const titleId = useId();
  const messageId = useId();
  const sentId = useId();
  const countId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const log = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLTextAreaElement>(null);
  const { pending } = chat;
  const key = chatKey(recordId, finding.identity);
  const draft = talk.drafts[key] ?? "";
  const size = messageBytes(draft);
  const tooLong = size > maxMessageBytes;
  const other = pending ? undefined : talk.turns.find((turn) => !turn.result);
  const ready = size > 0 && !tooLong && !pending && !other && !talk.sending;
  const failure = talk.failure.key === key ? talk.failure.text : "";
  const destination =
    home?.rows.find((row) => row.label === "Runs on")?.value ?? "";

  // The end of the latest message counts as seen once it shows.
  const { latest, see } = talk;
  const ended =
    latest?.result &&
    latest.request.record_id === recordId &&
    latest.request.finding === finding.identity
      ? latest.id
      : "";
  useEffect(() => {
    if (ended !== "" && heading.current?.offsetParent !== null) {
      see(ended);
    }
  }, [ended, see, open]);

  // A discussion starts at its end, and stays there as it grows.
  const shown = `${chat.turns.length} ${pending?.id ?? ""} ${ended}`;
  const before = useRef(shown);
  useEffect(() => {
    if (log.current) {
      log.current.scrollTop = log.current.scrollHeight;
    }
    if (before.current !== shown) {
      before.current = shown;
      log.current?.lastElementChild?.scrollIntoView?.({ block: "nearest" });
    }
  }, [shown]);
  useEffect(() => {
    if (open) {
      heading.current?.focus();
      const turns = log.current?.querySelectorAll(".chat-turn") ?? [];
      turns[turns.length - 1]?.scrollIntoView?.({ block: "nearest" });
    }
  }, [open]);

  const send = (recheck: boolean) => {
    if (!ready) {
      return;
    }
    box.current?.focus({ preventScroll: true });
    talk.send({
      record_id: recordId,
      finding: finding.identity,
      message: draft.trim(),
      ...(recheck ? { recheck } : {}),
    });
  };
  const stop = (turn: Turn) => {
    box.current?.focus({ preventScroll: true });
    talk.stop(turn.id);
  };

  return (
    <section className="chat" aria-labelledby={titleId}>
      <header className="chat-head">
        <button type="button" className="back-link chat-back" onClick={onBack}>
          <ArrowLeftIcon />
          Finding
        </button>
        <h2 id={titleId} className="label" tabIndex={-1} ref={heading}>
          Discuss this finding
        </h2>
        <p className="caption chat-about">{finding.title}</p>
        {chat.withdrawn && (
          <p className="chat-verdict tone-ok">
            <CheckIcon />
            <span>Withdrawn by this discussion</span>
          </p>
        )}
      </header>

      <div
        className="chat-log"
        role="log"
        aria-label="Discussion with the checker"
        tabIndex={0}
        ref={log}
      >
        {chat.turns.map((turn, index) => (
          <div className="chat-turn" key={`${turn.at}-${index}`}>
            <Asked message={turn.message} recheck={turn.recheck ?? false} />
            {recordId !== "" && (
              <SaveLearning
                message={turn.message}
                path={finding.path}
                onSave={(text, paths) =>
                  onSaveLearning({
                    record_id: recordId,
                    finding: finding.identity,
                    text,
                    paths,
                  })
                }
              />
            )}
            <Answered turn={turn} />
          </div>
        ))}
        {pending && (
          <div className="chat-turn">
            <Asked
              message={pending.request.message}
              recheck={pending.request.recheck ?? false}
            />
            <Waiting turn={pending} />
          </div>
        )}
        {!pending &&
          chat.notices.map((notice, index) => (
            <p className="caption" key={index}>
              {notice}
            </p>
          ))}
        {!pending && chat.problem !== "" && (
          <div className="callout tone-box-high">
            <p className="callout-title">
              {chat.answered ? "The answer was not kept" : "No answer"}
            </p>
            <p>{sentence(chat.problem)}</p>
            <Commands text={chat.hint} />
          </div>
        )}
        {recordId === "" ? (
          <p className="muted">
            This review was not saved, so its findings cannot be discussed.
          </p>
        ) : (
          chat.turns.length === 0 &&
          !pending &&
          chat.problem === "" && (
            <p className="muted">
              Ask why this is a problem, or tell the checker something it could
              not know and ask it to check the finding again. The checker can
              confirm or withdraw this finding, but it never adds new ones, and
              the review's result does not change.
            </p>
          )
        )}
      </div>

      {recordId !== "" && (
        <form
          className="chat-form"
          onSubmit={(event) => {
            event.preventDefault();
            send(false);
          }}
        >
          {pending && talk.lost && (
            <p className="callout tone-box-medium" role="status">
              Lost the connection to yu ui. Trying again.
            </p>
          )}
          {failure !== "" && (
            <p className="callout tone-box-high" role="alert">
              {sentence(failure)}
            </p>
          )}
          {other && (
            <div className="chat-other">
              <span className="caption">
                The checker is answering about another finding.
              </span>
              <button
                type="button"
                className="link-button"
                onClick={() => onOpenTurn(other)}
              >
                Show it
              </button>
            </div>
          )}
          <div className="section-head">
            <label htmlFor={messageId} className="label">
              Your message
            </label>
            <span
              id={countId}
              className={
                tooLong ? "caption numeric tone-high" : "caption numeric"
              }
            >
              {draft !== "" ? (
                `${size} of ${maxMessageBytes} bytes`
              ) : (
                <span className="keys-hint">
                  <kbd>{modifierName()}</kbd> <kbd>Enter</kbd> sends
                </span>
              )}
            </span>
          </div>
          <textarea
            id={messageId}
            className="note chat-box"
            rows={3}
            ref={box}
            readOnly={pending !== undefined || talk.sending}
            aria-invalid={tooLong || undefined}
            aria-describedby={`${countId} ${sentId}`}
            placeholder={
              pending
                ? "You can write again once the checker answers."
                : "Ask about this finding, or add context for the checker."
            }
            value={draft}
            onChange={(event) => talk.setDraft(key, event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
                event.preventDefault();
                send(false);
              }
            }}
          />
          <p className="caption" id={sentId}>
            Sending shares your message, the earlier messages, the finding and
            the related source from this review with the checker's provider,
            after a scan for secrets.
            {destination !== "" && ` The checker runs on ${destination}.`}
          </p>
          <div className="actions chat-actions">
            {pending ? (
              <button
                type="button"
                className="button button-danger"
                disabled={pending.stopping}
                onClick={() => stop(pending)}
              >
                {pending.stopping ? "Stopping…" : "Stop the answer"}
              </button>
            ) : (
              <>
                <button
                  type="button"
                  className="button"
                  disabled={!ready}
                  onClick={() => send(true)}
                >
                  Send and re-check
                </button>
                <button
                  type="submit"
                  className="button button-primary"
                  disabled={!ready}
                >
                  Send
                </button>
              </>
            )}
          </div>
        </form>
      )}
    </section>
  );
}
