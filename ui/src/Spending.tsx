import { plural, sentence } from "./format";
import { StateIcon } from "./Icons";
import { Command } from "./parts";
import type { KeySpending } from "./types";

function standing(key: KeySpending): string {
  if (!key.limit) {
    return "No limit set";
  }
  const used = `${key.percent}% used`;
  if (key.state === "fail") {
    return `${used}, ${key.percent > 100 ? "over" : "at"} the limit. No review starts until you raise it or the ${key.period} ends.`;
  }
  return key.state === "attention" ? `${used}, above an alert level` : used;
}

function Key({
  spending,
  monthly,
}: {
  spending: KeySpending;
  monthly: boolean;
}) {
  const { label, limit, percent, state, unreported = 0 } = spending;
  const amount = [
    limit ? `of ${limit}` : "",
    monthly ? "" : `this ${spending.period}`,
  ].filter((part) => part !== "");
  const alerting = state === "attention" || state === "fail";
  let intro = limit ? "To change the limit:" : "To set a limit:";
  if (spending.problem) {
    intro = "To see the problem:";
  }
  return (
    <li className="spending-key">
      <h3 className="mono-small muted">{label}</h3>
      {spending.problem ? (
        <p className="spending-state tone-fail">
          <StateIcon state="fail" />
          <span>{sentence(spending.problem)}</span>
        </p>
      ) : (
        <>
          <p className="numeric">
            <strong className="title">{spending.spent}</strong>{" "}
            <span className="muted">{amount.join(" ")}</span>
          </p>
          {limit && (
            <div
              className={`meter meter-${state}`}
              role="meter"
              aria-label={`Spending of ${label}`}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={Math.min(percent, 100)}
              aria-valuetext={`${spending.spent} of ${limit}, ${percent}%`}
            >
              <span style={{ width: `${Math.min(percent, 100)}%` }} />
            </div>
          )}
          <div className="spending-line">
            <p
              className={
                alerting ? `spending-state tone-${state}` : "spending-state"
              }
            >
              {alerting && <StateIcon state={state} />}
              <span>{standing(spending)}</span>
            </p>
            {spending.alerts && (
              <p className="caption">Alerts at {spending.alerts}</p>
            )}
          </div>
          {unreported > 0 && (
            <p className="caption">
              {plural(
                unreported,
                "review is counted at the most it could have cost, because the provider did not report its usage.",
                "reviews are counted at the most they could have cost, because the provider did not report their usage.",
              )}
            </p>
          )}
        </>
      )}
      <div className="spending-command">
        <p className="caption">{intro}</p>
        <Command command={spending.next} />
      </div>
    </li>
  );
}

// SpendingCard shows what each key of the setup spent of its limit.
export function SpendingCard({ keys }: { keys: KeySpending[] }) {
  const monthly = keys.every((key) => key.period === "month");
  return (
    <section className="card" aria-labelledby="spending-title">
      <h2 id="spending-title" className="headline">
        {monthly ? "Spending this month" : "Spending"}
      </h2>
      <ul className="spending-keys">
        {keys.map((key) => (
          <Key key={key.label} spending={key} monthly={monthly} />
        ))}
      </ul>
      {keys.some((key) => !key.problem) && (
        <p className="caption">
          These totals are upper-bound estimates, not a bill.
        </p>
      )}
    </section>
  );
}
