import { useEffect, useState } from "react";
import {
  changeLearning,
  errorText,
  isUnauthorized,
  listLearnings,
  reopenFinding,
} from "./api";
import { learningScope, severityName } from "./format";
import type { Home, Learning, TrackedIgnore } from "./types";

interface SettingsProps {
  home: Home | null;
  onChanged: () => void;
  onUnauthorized: () => void;
}

// Settings lists the findings you ignore in this repository, each with your
// reason and Reopen, and the learnings of the repository. They are kept on
// this computer only.
export function Settings({ home, onChanged, onUnauthorized }: SettingsProps) {
  const ignores = home?.ignores ?? [];
  const more = home?.ignores_not_listed ?? 0;
  return (
    <div className="page narrow">
      <div className="page-head">
        <h1 className="title" data-align="page">
          Settings
        </h1>
      </div>
      <section
        className="card group"
        aria-label="Ignored findings"
        data-align="page"
      >
        <div className="card-head">
          <h2 className="label">Ignored findings</h2>
          <p className="muted">
            Later reviews list these apart and never block on them, unless one
            is reported at a higher severity. They are kept on this computer
            only and never sent to a model.
          </p>
        </div>
        {ignores.length === 0 ? (
          <p className="muted">
            You ignore no finding in this repository. Ignore one from its
            review.
          </p>
        ) : (
          ignores.map((ignore) => (
            <IgnoredRow
              key={ignore.key}
              ignore={ignore}
              onChanged={onChanged}
              onUnauthorized={onUnauthorized}
            />
          ))
        )}
        {more > 0 && (
          <p className="caption muted">
            {more} more are not listed; <code>yu findings</code> lists them all.
          </p>
        )}
      </section>
      <Learnings onUnauthorized={onUnauthorized} />
    </div>
  );
}

// Learnings lists the learnings of the repository, each with a switch that
// turns it on or off and Remove, which asks first.
function Learnings({ onUnauthorized }: { onUnauthorized: () => void }) {
  const [learnings, setLearnings] = useState<Learning[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let current = true;
    listLearnings().then(
      (all) => current && setLearnings(all),
      (failure: unknown) => {
        if (!current) {
          return;
        }
        if (isUnauthorized(failure)) {
          onUnauthorized();
        }
        setError(errorText(failure));
      },
    );
    return () => {
      current = false;
    };
  }, [onUnauthorized]);
  const changed = (id: string, enabled: boolean | null) =>
    setLearnings((all) =>
      (all ?? []).flatMap((learning) => {
        if (learning.id !== id) {
          return [learning];
        }
        return enabled === null ? [] : [{ ...learning, enabled }];
      }),
    );
  return (
    <section className="card group" aria-label="Learnings" data-align="page">
      <div className="card-head">
        <h2 className="label">Learnings</h2>
        <p className="muted">
          Later reviews give the finder each learning that is on and matches a
          changed file; the checker never sees them. Save one from your message
          in a finding's discussion. <code>yu learn edit</code> changes the
          text.
        </p>
      </div>
      {error !== "" && (
        <p className="caption tone-high" role="alert">
          {error}
        </p>
      )}
      {learnings !== null && learnings.length === 0 && (
        <p className="muted">This repository has no learnings yet.</p>
      )}
      {learnings?.map((learning) => (
        <LearningRow
          key={learning.id}
          learning={learning}
          onChanged={changed}
          onUnauthorized={onUnauthorized}
        />
      ))}
    </section>
  );
}

function LearningRow({
  learning,
  onChanged,
  onUnauthorized,
}: {
  learning: Learning;
  onChanged: (id: string, enabled: boolean | null) => void;
  onUnauthorized: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState("");
  const change = async (command: "enable" | "disable" | "remove") => {
    setBusy(true);
    setError("");
    try {
      await changeLearning(learning.id, command);
      onChanged(
        learning.id,
        command === "remove" ? null : command === "enable",
      );
    } catch (failure) {
      if (isUnauthorized(failure)) {
        onUnauthorized();
      }
      setError(errorText(failure));
    } finally {
      setBusy(false);
      setConfirming(false);
    }
  };
  return (
    <div className="setting">
      <div className="setting-text">
        <h3 className="label">
          {learning.id}{" "}
          <span className="muted">
            ({learning.enabled ? "On" : "Off"} · {learningScope(learning.paths)}
            )
          </span>
        </h3>
        <p className="prewrap">{learning.text}</p>
        {confirming && (
          <div
            className="callout tone-box-medium"
            role="alertdialog"
            aria-labelledby={`${learning.id}-confirm`}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                setConfirming(false);
              }
            }}
          >
            <p id={`${learning.id}-confirm`} className="callout-title">
              Remove {learning.id}?
            </p>
            <div className="actions">
              <button
                type="button"
                className="button button-danger"
                disabled={busy}
                onClick={() => void change("remove")}
              >
                Remove it
              </button>
              <button
                type="button"
                className="button"
                autoFocus
                onClick={() => setConfirming(false)}
              >
                Keep it
              </button>
            </div>
          </div>
        )}
        {error !== "" && (
          <p className="caption tone-high" role="alert">
            {error}
          </p>
        )}
      </div>
      <div className="pills">
        <input
          type="checkbox"
          role="switch"
          className="switch"
          aria-label={`Use ${learning.id}`}
          checked={learning.enabled}
          disabled={busy}
          onChange={(event) =>
            void change(event.target.checked ? "enable" : "disable")
          }
        />
        {!confirming && (
          <button
            type="button"
            className="button"
            disabled={busy}
            aria-label={`Remove ${learning.id}`}
            onClick={() => setConfirming(true)}
          >
            Remove
          </button>
        )}
      </div>
    </div>
  );
}

function IgnoredRow({
  ignore,
  onChanged,
  onUnauthorized,
}: {
  ignore: TrackedIgnore;
  onChanged: () => void;
  onUnauthorized: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const reopen = async () => {
    setBusy(true);
    setError("");
    try {
      await reopenFinding(ignore.key);
      onChanged();
    } catch (failure) {
      if (isUnauthorized(failure)) {
        onUnauthorized();
      }
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  };
  const when = ignore.ignored_at.slice(0, 10);
  return (
    <div className="setting">
      <div className="setting-text">
        <h3 className="label">
          {ignore.title} <span className="muted">({ignore.key})</span>
        </h3>
        <p className="muted">
          {severityName(ignore.severity)} · {ignore.path}:{ignore.start_line}-
          {ignore.end_line}
        </p>
        <p className="prewrap">
          Ignored {when} at {severityName(ignore.ignored_severity)}:{" "}
          {ignore.reason}
        </p>
        {error !== "" && (
          <p className="caption tone-high" role="alert">
            {error}
          </p>
        )}
      </div>
      <button
        type="button"
        className="button"
        disabled={busy}
        aria-label={`Reopen ${ignore.key}`}
        onClick={() => void reopen()}
      >
        Reopen
      </button>
    </div>
  );
}
