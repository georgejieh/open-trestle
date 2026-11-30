import { useId, useState, type ReactNode } from "react";
import { plural, sentence } from "./format";
import { AlertIcon, CheckIcon } from "./Icons";
import { matches } from "./matching";
import { Commands } from "./parts";
import type {
  SetupModel,
  SetupNote,
  SetupProblem,
  SetupQuestion,
  SetupServer,
} from "./types";

// shownModels bounds how many models a picker lists at once.
const shownModels = 40;

// problemOf is what is wrong with a question: an answer the server refused,
// or after a try to go on, a missing one.
export function problemOf(
  question: SetupQuestion | undefined,
  tried: boolean,
  value = question?.value ?? "",
  missing = "Fill this in to continue.",
): string {
  const open =
    tried &&
    question?.missing === true &&
    (question.kind === "yesno" || value.trim() === "");
  return question?.problem || (open ? missing : "");
}

export function FieldError({ id, text }: { id: string; text: string }) {
  return (
    <p id={id} className="field-error tone-fail">
      <AlertIcon />
      <span>{sentence(text)}</span>
    </p>
  );
}

export function TextField({
  question,
  value,
  problem,
  help,
  action,
  onChange,
}: {
  question: SetupQuestion;
  value: string;
  problem: string;
  help?: ReactNode;
  action?: ReactNode;
  onChange: (value: string) => void;
}) {
  const id = useId();
  return (
    <div className="field">
      <label className="label" htmlFor={id}>
        {question.label}
      </label>
      <div className="field-row">
        <input
          id={id}
          className="input"
          type="text"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          value={value}
          aria-invalid={problem !== ""}
          aria-describedby={problem !== "" ? `${id}-error` : `${id}-help`}
          onChange={(event) => onChange(event.target.value)}
        />
        {action}
      </div>
      {problem !== "" ? (
        <FieldError id={`${id}-error`} text={problem} />
      ) : (
        help && (
          <p id={`${id}-help`} className="caption">
            {help}
          </p>
        )
      )}
    </div>
  );
}

export function SwitchField({
  label,
  help,
  checked,
  problem = "",
  onChange,
}: {
  label: string;
  help?: string;
  checked: boolean;
  problem?: string;
  onChange: (checked: boolean) => void;
}) {
  const id = useId();
  return (
    <div className="field">
      <div className="setting switch-field">
        <div className="setting-text">
          <label className="label" htmlFor={id}>
            {label}
          </label>
          {help && (
            <p className="caption" id={`${id}-help`}>
              {help}
            </p>
          )}
        </div>
        <input
          id={id}
          type="checkbox"
          role="switch"
          className="switch"
          checked={checked}
          aria-invalid={problem !== ""}
          aria-describedby={problem !== "" ? `${id}-error` : `${id}-help`}
          onChange={(event) => onChange(event.target.checked)}
        />
      </div>
      {problem !== "" && <FieldError id={`${id}-error`} text={problem} />}
    </div>
  );
}

export function Notes({ notes }: { notes: SetupNote[] }) {
  if (notes.length === 0) {
    return null;
  }
  return (
    <ul className="setup-notes">
      {notes.map((note) => (
        <li
          key={note.text}
          className={note.warning ? "setup-note tone-medium" : "setup-note"}
        >
          {note.warning ? <AlertIcon /> : <CheckIcon className="tone-ok" />}
          <span>{note.text}</span>
        </li>
      ))}
    </ul>
  );
}

// Problem is something that stops a step, with the commands that fix it.
export function Problem({
  problem,
  quiet = false,
  checking,
  onAgain,
}: {
  problem: SetupProblem;
  quiet?: boolean;
  checking: boolean;
  onAgain: () => void;
}) {
  return (
    <div
      className={quiet ? "callout tone-box-muted" : "callout tone-box-high"}
      role={quiet ? undefined : "alert"}
      data-align="page"
    >
      <p>{sentence(problem.text)}</p>
      {problem.commands && <Commands text={problem.commands.join("\n")} />}
      {problem.again && (
        <button
          type="button"
          className="button"
          aria-busy={checking}
          onClick={onAgain}
        >
          {checking ? "Checking…" : "Check again"}
        </button>
      )}
    </div>
  );
}

// ServerChoice picks a model server on this machine, or takes an address.
export function ServerChoice({
  label,
  servers,
  value,
  problem,
  checking,
  onPick,
  onAgain,
}: {
  label: string;
  servers: SetupServer[];
  value: string;
  problem: string;
  checking: boolean;
  onPick: (endpoint: string) => void;
  onAgain: () => void;
}) {
  const id = useId();
  const known = servers.some((server) => server.endpoint === value);
  const [other, setOther] = useState(!known && value !== "");
  const [address, setAddress] = useState(known ? "" : value);
  const found = servers.some((server) => server.models > 0);
  return (
    <fieldset className="card setup-group">
      <legend className="headline">{label}</legend>
      <p className="muted" role="status">
        {checking && "Looking for model servers…"}
        {!checking &&
          !found &&
          "No model server is answering at the usual addresses. Start yours, then check again."}
      </p>
      <div className="options">
        {servers.map((server) => (
          <label key={server.endpoint} className="option">
            <input
              type="radio"
              name={id}
              checked={!other && value === server.endpoint}
              aria-invalid={problem !== "" && !other}
              aria-describedby={problem !== "" ? `${id}-error` : undefined}
              onChange={() => {
                setOther(false);
                onPick(server.endpoint);
              }}
            />
            <span className="option-text">
              <span className="strong">{server.name}</span>
              <span className="mono-small muted">{server.endpoint}</span>
            </span>
            <span className={server.models > 0 ? "tone-ok" : "muted"}>
              {server.models > 0
                ? plural(server.models, "model", "models")
                : "Not answering"}
            </span>
          </label>
        ))}
        <label className="option">
          <input
            type="radio"
            name={id}
            checked={other}
            aria-invalid={problem !== "" && !other}
            aria-describedby={problem !== "" ? `${id}-error` : undefined}
            onChange={() => setOther(true)}
          />
          <span className="option-text">Another address on this machine</span>
        </label>
      </div>
      {other && (
        <div className="field">
          <label className="label" htmlFor={`${id}-address`}>
            Server API address
          </label>
          <div className="field-row">
            <input
              id={`${id}-address`}
              className="input"
              type="text"
              autoComplete="off"
              spellCheck={false}
              placeholder="http://127.0.0.1:11434/v1"
              value={address}
              aria-invalid={problem !== ""}
              aria-describedby={problem !== "" ? `${id}-error` : undefined}
              onChange={(event) => setAddress(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  onPick(address);
                }
              }}
            />
            <button
              type="button"
              className="button"
              onClick={() => onPick(address)}
            >
              Use this address
            </button>
          </div>
        </div>
      )}
      {problem !== "" && <FieldError id={`${id}-error`} text={problem} />}
      <div>
        <button type="button" className="button" onClick={onAgain}>
          Check again
        </button>
      </div>
    </fieldset>
  );
}

// ModelPicker lists models with their family, price and notes, narrowed by
// what is typed. Enter picks an exact ID or the only match, and the button
// takes text that is not in the list. Without a list, the ID is typed.
export function ModelPicker({
  title,
  about,
  models,
  value,
  problem,
  facts,
  onPick,
  onType,
}: {
  title: string;
  about: string;
  models: SetupModel[];
  value: string;
  problem: string;
  facts: string[];
  onPick: (id: string) => void;
  onType: (id: string) => void;
}) {
  const id = useId();
  const listed = models.length > 0;
  const [query, setQuery] = useState("");
  const words = query.trim();
  const found =
    words === ""
      ? models
      : models.filter((model) =>
          matches([model.id, model.family ?? ""].join(" "), words),
        );
  const shown = found.slice(0, shownModels);
  const exact = models.find((model) => model.id === words);
  const chosen = models.find((model) => model.id === value);
  if (chosen && found.includes(chosen) && !shown.includes(chosen)) {
    shown.unshift(chosen);
  }
  const more = found.length - shown.length;
  return (
    <section className="card picker" aria-labelledby={`${id}-title`}>
      <div className="picker-head">
        <h2 id={`${id}-title`} className="headline">
          {title}
        </h2>
        <p className="caption">{about}</p>
      </div>
      <p className={value === "" ? "picked muted" : "picked"}>
        {value === "" ? "Not chosen yet" : <code>{value}</code>}
        {chosen?.family && (
          <span className="family">{chosen.family} family</span>
        )}
      </p>
      {facts.length > 0 && (
        <ul className="facts">
          {facts.map((fact) => (
            <li key={fact} className="caption">
              {sentence(fact)}
            </li>
          ))}
        </ul>
      )}
      <div className="field">
        <label className="label" htmlFor={`${id}-search`}>
          {listed ? "Search, or type an exact ID" : "Model ID"}
        </label>
        <input
          id={`${id}-search`}
          className="input"
          type="text"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          value={listed ? query : value}
          aria-invalid={problem !== ""}
          aria-describedby={problem !== "" ? `${id}-error` : undefined}
          onChange={(event) => (listed ? setQuery : onType)(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && listed) {
              event.preventDefault();
              const only = found.length === 1 ? found[0] : undefined;
              const picked = exact ?? (words === "" ? undefined : only);
              if (picked) {
                onPick(picked.id);
              }
            }
          }}
        />
        {problem !== "" && <FieldError id={`${id}-error`} text={problem} />}
      </div>
      {shown.length > 0 && (
        <div
          className="picker-list"
          role="radiogroup"
          aria-label={`${title} models`}
        >
          {shown.map((model) => (
            <label key={model.id} className="option">
              <input
                type="radio"
                name={id}
                checked={model.id === value}
                onChange={() => onPick(model.id)}
              />
              <span className="option-text">
                <span className="mono-small">{model.id}</span>
                <span className="caption">
                  {[
                    model.family ?? "",
                    model.price ?? "",
                    ...(model.notes ?? []),
                  ]
                    .filter((part) => part !== "")
                    .join(" · ")}
                </span>
              </span>
            </label>
          ))}
        </div>
      )}
      <p className="visually-hidden" role="status">
        {listed && plural(found.length, "model", "models")}
      </p>
      {more > 0 && (
        <p className="caption">
          {more} more; type part of a name to narrow the list.
        </p>
      )}
      {listed && words !== "" && !exact && (
        <div>
          <button
            type="button"
            className="button"
            onClick={() => onPick(words)}
          >
            Use “{words}” exactly as typed
          </button>
        </div>
      )}
    </section>
  );
}
