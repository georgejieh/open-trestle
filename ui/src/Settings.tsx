import { useState } from "react";
import { errorText, isUnauthorized, reopenFinding } from "./api";
import { severityName } from "./format";
import type { Home, TrackedIgnore } from "./types";

interface SettingsProps {
  home: Home | null;
  onChanged: () => void;
  onUnauthorized: () => void;
}

// Settings lists the findings you ignore in this repository, each with your
// reason and Reopen. They are kept on this computer only.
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
            {more} more are not listed; <code>trestle findings</code> lists them
            all.
          </p>
        )}
      </section>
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
