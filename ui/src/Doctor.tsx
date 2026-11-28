import { plural } from "./format";
import { Command, ErrorCard, Rows } from "./parts";
import type { Home, Section } from "./types";

interface DoctorProps {
  sections: Section[] | null;
  error: string;
  checking: boolean;
  onRun: () => void;
}

export function Doctor({ sections, error, checking, onRun }: DoctorProps) {
  const problems = (sections ?? []).reduce(
    (count, section) =>
      count + section.rows.filter((row) => row.state === "fail").length,
    0,
  );
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1 className="page-title">Doctor</h1>
          <p className="muted">
            Checks the install, the repository, the setup and the keys.
          </p>
        </div>
        <button
          type="button"
          className="button"
          onClick={onRun}
          disabled={checking}
        >
          {checking ? "Checking…" : "Run again"}
        </button>
      </div>
      {error !== "" ? (
        <ErrorCard message={error} retry={onRun} />
      ) : sections === null || checking ? (
        <p className="muted" role="status">
          Checking…
        </p>
      ) : (
        <>
          <p
            className={problems > 0 ? "tone-high strong" : "tone-ok strong"}
            role="status"
          >
            {problems > 0
              ? plural(problems, "problem", "problems")
              : "No problems"}
          </p>
          {sections.map((section, index) => (
            <section
              className="card"
              key={`${section.title}-${index}`}
              aria-labelledby={`doctor-${index}`}
            >
              <h2 id={`doctor-${index}`} className="card-title">
                {section.title}
              </h2>
              <Rows rows={section.rows} />
            </section>
          ))}
        </>
      )}
    </div>
  );
}

export function SetupInfo({ home }: { home: Home | null }) {
  const rows = (home?.rows ?? []).filter((row) => row.label !== "Last run");
  return (
    <div className="stack narrow">
      <div>
        <h1 className="page-title">Setup</h1>
        <p className="muted">
          Setup is not available in the browser yet. Run this in a terminal in
          the repository:
        </p>
      </div>
      <Command command="trestle init" />
      <p className="muted">Then reload this page.</p>
      {rows.length > 0 && (
        <section className="card" aria-labelledby="setup-now">
          <h2 id="setup-now" className="card-title">
            {home?.ready ? "Current setup" : "Setup needed"}
          </h2>
          <Rows rows={rows} />
        </section>
      )}
    </div>
  );
}
