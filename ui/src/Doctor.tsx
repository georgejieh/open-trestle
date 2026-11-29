import { plural, problemCount, setupCommand, withoutSetup } from "./format";
import { StateIcon } from "./Icons";
import { Command, ErrorCard, Rows, Skeleton } from "./parts";
import type { Home, Section } from "./types";

interface DoctorProps {
  sections: Section[] | null;
  error: string;
  checking: boolean;
  onRun: () => void;
}

export function Doctor({ sections, error, checking, onRun }: DoctorProps) {
  const problems = problemCount(sections ?? []);
  return (
    <div className="page narrow">
      <div className="page-head page-head-split">
        <div className="page-head-text">
          <h1 className="title" data-align="page">
            Doctor
          </h1>
          <p className="muted" data-align="page">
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
        <div className="card" data-align="page">
          <Skeleton label="Checking…" lines={4} />
        </div>
      ) : (
        <>
          <p
            className={problems > 0 ? "status-line tone-high" : "status-line"}
            role="status"
            data-align="page"
          >
            <span className="state" aria-hidden="true">
              <StateIcon state={problems > 0 ? "fail" : "ok"} />
            </span>
            <span className="label">
              {problems > 0
                ? plural(problems, "problem", "problems")
                : "No problems"}
            </span>
          </p>
          {sections.map((section, index) => (
            <section
              className="card"
              key={`${section.title}-${index}`}
              aria-labelledby={`doctor-${index}`}
              data-align="page"
            >
              <h2 id={`doctor-${index}`} className="headline">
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
  const rows = withoutSetup(home?.rows ?? []).filter(
    (row) => row.label !== "Last run",
  );
  return (
    <div className="page narrow">
      <div className="page-head">
        <h1 className="title" data-align="page">
          Setup
        </h1>
        <p className="muted" data-align="page">
          Setup is not available in the browser yet. Run this in a terminal in
          the repository, then reload this page:
        </p>
      </div>
      <div data-align="page">
        <Command command={setupCommand} />
      </div>
      {rows.length > 0 && (
        <section className="card" aria-labelledby="setup-now" data-align="page">
          <h2 id="setup-now" className="headline">
            {home?.ready ? "Current setup" : "Setup needed"}
          </h2>
          <Rows rows={rows} />
        </section>
      )}
    </div>
  );
}
