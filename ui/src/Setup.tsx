import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import { plural, sentence } from "./format";
import { AlertIcon, ArrowLeftIcon, CheckIcon } from "./Icons";
import { Command, Commands, Rows, Skeleton } from "./parts";
import { ChatGPTSignIn } from "./SetupChatGPT";
import type { SetupControl } from "./useSetup";
import {
  FieldError,
  ModelPicker,
  Notes,
  Problem,
  problemOf,
  ServerChoice,
  SwitchField,
  TextField,
} from "./SetupFields";
import type {
  Home,
  Row,
  SetupChange,
  SetupKey,
  SetupNote,
  SetupProvider,
  SetupQuestion,
  SetupSignin,
  SetupState,
} from "./types";

const steps = [
  { name: "Where models run", next: "" },
  { name: "Models", next: "Continue to models" },
  { name: "Spending limit", next: "Continue to spending limit" },
  { name: "Repository checks", next: "Continue to repository checks" },
  { name: "Review and save", next: "Continue to review" },
];

// The questions of the models step that its pickers ask.
const modelQuestions = [
  "generation-model",
  "verification-model",
  "verification-endpoint",
];

// Heading takes the focus when what it heads changes.
function Heading({ of, children }: { of: string; children: ReactNode }) {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    ref.current?.focus({ preventScroll: true });
    window.scrollTo?.(0, 0);
  }, [of]);
  return (
    <h1 ref={ref} tabIndex={-1} className="title setup-title" data-align="page">
      {children}
    </h1>
  );
}

// SetupScreen is where a repository stands without a session: how to set it
// up, or its setup.
export function SetupScreen({
  home,
  control,
  onOpen,
}: {
  home: Home | null;
  control: SetupControl;
  onOpen: () => void;
}) {
  const rows = withoutInit(
    (home?.rows ?? []).filter((row) => row.label !== "Last run"),
  );
  const ready = home?.ready === true;
  let label = ready ? "Change setup" : "Set up this repository";
  if (control.working === "open") {
    label = "Opening…";
  } else if (control.error !== "" && !ready) {
    label = "Try again";
  }
  return (
    <div className="page narrow">
      <div className="page-head page-head-split">
        <div className="page-head-text">
          <h1 className="title" data-align="page">
            Setup
          </h1>
          <p className="muted" data-align="page">
            {ready
              ? "Change where the models run, the API key, the spending limit and the repository checks."
              : "Set up this repository to review its changes."}
          </p>
        </div>
        <button
          type="button"
          className={ready ? "button" : "button button-primary"}
          aria-busy={control.working === "open"}
          onClick={onOpen}
        >
          {label}
        </button>
      </div>
      {control.error !== "" && <SetupError text={control.error} />}
      {rows.length > 0 && (
        <section className="card" aria-labelledby="setup-now" data-align="page">
          <h2 id="setup-now" className="headline">
            {ready ? "Current setup" : "Setup needed"}
          </h2>
          <Rows rows={rows} />
        </section>
      )}
      <TerminalAlternative />
    </div>
  );
}

// withoutInit is rows without the command that the setup button stands for.
export function withoutInit(rows: Row[]): Row[] {
  return rows.map((row) =>
    row.next?.includes("trestle init") ? { ...row, next: undefined } : row,
  );
}

// TerminalAlternative is the command that does the same.
function TerminalAlternative() {
  return (
    <div className="setup-terminal">
      <p className="caption">Or run this in a terminal:</p>
      <Command command="trestle init" />
    </div>
  );
}

function SetupError({ text }: { text: string }) {
  return (
    <div className="callout tone-box-high" role="alert" data-align="page">
      <p>{sentence(text)}</p>
    </div>
  );
}

interface FlowProps {
  control: SetupControl;
  onClose: () => void;
  // onDone is a setup that is saved and can review.
  onDone: () => void;
}

// SetupFlow is the setup session in progress.
export function SetupFlow({ control, onClose, onDone }: FlowProps) {
  const { state, error } = control;
  const saved = state?.phase === "saved" ? state.saved : undefined;
  const finished =
    saved?.ready === true &&
    (saved.rows ?? []).every((row) => row.state === "ok");
  const done = useRef(onDone);
  done.current = onDone;
  useEffect(() => {
    if (finished) {
      done.current();
    }
  }, [finished]);

  if (!state || state.phase === "opening" || finished) {
    return (
      <div className="page narrow">
        <h1 className="title">Setup</h1>
        <Skeleton label="Reading the repository" lines={3} />
      </div>
    );
  }
  const problem = error !== "" && <SetupError text={error} />;
  switch (state.phase) {
    case "steps":
      return (
        <Steps
          key={state.session}
          state={state}
          control={control}
          problem={problem}
          onClose={onClose}
        />
      );
    case "choose":
      return (
        <Changes
          key={state.session}
          state={state}
          control={control}
          problem={problem}
          onClose={onClose}
        />
      );
    case "saved":
      return (
        <Saved
          state={state}
          control={control}
          problem={problem}
          onClose={onClose}
        />
      );
    default:
      return (
        <div className="page narrow">
          <Heading of="blocked">This repository cannot be set up yet</Heading>
          {problem}
          {state.problem && (
            <Problem
              problem={{ ...state.problem, again: true }}
              checking={control.working === "reload"}
              onAgain={() => void control.send({ action: "reload" })}
            />
          )}
          <div>
            <button type="button" className="button" onClick={onClose}>
              Close
            </button>
          </div>
        </div>
      );
  }
}

interface PartProps {
  state: SetupState;
  control: SetupControl;
  problem: ReactNode;
  onClose: () => void;
}

function Steps({ state, control, problem, onClose }: PartProps) {
  const { step } = state;
  const { send, working } = control;
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [tried, setTried] = useState(0);
  const [attempt, setAttempt] = useState(0);
  const [probe, setProbe] = useState(false);
  const keyInput = useRef<HTMLInputElement>(null);
  const form = useRef<HTMLFormElement>(null);

  // A step that cannot go on moves to what it needs.
  useEffect(() => {
    if (attempt > 0) {
      form.current
        ?.querySelector<HTMLElement>("[aria-invalid='true']")
        ?.focus();
    }
  }, [attempt]);

  const questions = (state.questions ?? []).filter(
    (question) => question.step === step,
  );
  const ask = (name: string) =>
    questions.find((question) => question.name === name);
  const notes = (state.notes ?? []).filter((note) => note.step === step);
  const isTried = tried === step;
  const valueOf = (question: SetupQuestion) =>
    draft[question.name] ?? question.value;
  const edit = (name: string, value: string) =>
    setDraft((current) => ({ ...current, [name]: value }));

  // typed is what was typed or picked on this step, and not taken yet.
  const typed = Object.fromEntries(
    Object.entries(draft).filter(
      ([name]) => name === "provider" || ask(name) !== undefined,
    ),
  );

  // answer sends answers and goes to a step.
  const answer = async (to: number, answers: Record<string, string>) => {
    const next = await send({ action: "answers", step: to, answers });
    if (next) {
      setDraft((current) =>
        Object.fromEntries(
          Object.entries(current).filter(
            ([name, value]) => answers[name] !== value,
          ),
        ),
      );
    }
    return next;
  };

  // pick sends an answer at once. Another provider, server or model ends
  // what was typed for the earlier one; only the commits stay.
  const pick = (answers: Record<string, string>, ends = true) => {
    const sent = ends
      ? Object.fromEntries(
          Object.entries(draft).filter(([name]) =>
            ["base", "head"].includes(name),
          ),
        )
      : {};
    Object.assign(sent, answers);
    setDraft((current) => (ends ? sent : { ...current, ...answers }));
    void answer(step, sent);
  };

  // withProposals is typed with what is proposed for a missing answer.
  const withProposals = () => ({
    ...Object.fromEntries(
      questions
        .filter(
          (question) =>
            question.kind !== "yesno" &&
            question.missing &&
            question.value !== "",
        )
        .map((question) => [question.name, question.value]),
    ),
    ...typed,
  });

  const go = async (to: number) => {
    if (working !== "") {
      return;
    }
    setTried(step);
    const input = keyInput.current;
    const key = input?.value ?? "";
    if (input && key.trim() !== "") {
      input.value = "";
      const taken = await send({ action: "key", key });
      if (!taken || taken.key?.problem) {
        input.focus();
        return;
      }
    }
    const next = await answer(to, withProposals());
    if (next && next.step < to) {
      setAttempt((count) => count + 1);
    } else if (next) {
      setTried(0);
    }
  };

  const reload = () => void send({ action: "reload" });
  const checking = working === "reload";
  const complete =
    step === 5 &&
    Object.keys(typed).length === 0 &&
    (state.declarations ?? []).length > 0;
  const next = Math.min(step + 1, 5);
  let forward = step === 5 ? "Continue" : steps[next - 1]!.next;
  if (complete) {
    forward = "Confirm and save";
  }
  if (working === "save") {
    forward = "Saving…";
  } else if (working === "key") {
    forward = "Checking the key…";
  } else if (working === "answers" && isTried) {
    forward = step === 1 ? "Reading the model list…" : "Checking…";
  }

  const stepProps: StepProps = {
    state,
    questions,
    ask,
    isTried,
    provider: draft.provider ?? state.route ?? state.provider ?? "",
    valueOf,
    edit,
    checking: checking || working === "answers",
    pick,
    reload,
  };
  const signIn = ask("chatgpt");
  const account = state.chatgpt && (
    <ChatGPTSignIn
      chat={state.chatgpt}
      revision={state.revision}
      working={working}
      problem={isTried && signIn?.missing ? (signIn.problem ?? "") : ""}
      others
      send={send}
    />
  );
  let body;
  switch (step) {
    case 1:
      body = (
        <ProviderStep {...stepProps} keyInput={keyInput} account={account} />
      );
      break;
    case 2:
      body = (
        <ModelsStep
          {...stepProps}
          notes={notes}
          signing={working === "signin"}
          onSignin={() => void send({ action: "signin" })}
        />
      );
      break;
    case 3:
      body = <SpendingStep {...stepProps} />;
      break;
    case 4:
      body = <ChecksStep {...stepProps} />;
      break;
    default:
      body = (
        <ReviewStep
          {...stepProps}
          probe={probe}
          onProbe={setProbe}
          fetching={working === "fetch"}
          onFetch={async (question) => {
            if (await answer(5, typed)) {
              void send({ action: "fetch", question });
            }
          }}
        />
      );
  }

  return (
    <form
      ref={form}
      className={step > 2 ? "page narrow" : "page"}
      autoComplete="off"
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        if (complete && working === "") {
          void send({ action: "save", probe });
        } else {
          void go(next);
        }
      }}
    >
      <ol className="setup-steps" aria-label="Steps" data-align="page">
        {steps.map(({ name }, index) => {
          const number = index + 1;
          const label = (
            <>
              <span className="setup-step-number" aria-hidden="true">
                {number < step ? <CheckIcon /> : number}
              </span>
              <span className="setup-step-name" aria-hidden="true">
                {name}
              </span>
              <span className="visually-hidden">{name}</span>
            </>
          );
          return (
            <li
              key={name}
              className={number < step ? "is-done" : undefined}
              aria-current={number === step ? "step" : undefined}
            >
              {number < step ? (
                <button
                  type="button"
                  className="setup-step"
                  onClick={() => void answer(number, typed)}
                >
                  {label}
                </button>
              ) : (
                <span className="setup-step">{label}</span>
              )}
            </li>
          );
        })}
      </ol>
      <StepHead state={state} />
      {problem}
      {state.busy && (
        <p className="muted" role="status">
          Working on it…
        </p>
      )}
      {state.problem && (
        <Problem problem={state.problem} checking={checking} onAgain={reload} />
      )}
      {body}
      {step !== 2 && <Notes notes={notes} />}
      <div className="form-actions setup-actions" data-align="page">
        <span className="muted">
          {step === 5
            ? `Setup will be saved in ${state.folder}.`
            : "Nothing is saved until the last step."}
        </span>
        <div className="actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          {step > 1 && (
            <button
              type="button"
              className="button"
              onClick={() => void answer(step - 1, typed)}
            >
              Back
            </button>
          )}
          <button
            type="submit"
            className="button button-primary"
            aria-busy={working !== ""}
          >
            {forward}
          </button>
        </div>
      </div>
    </form>
  );
}

const heads = [
  [
    "Where should the two models run?",
    "Each review scans the changed code for secrets, then sends it to the place you choose.",
  ],
  ["Which two models should review?", ""],
  ["Do you want a spending limit?", ""],
  ["Should reviews run this repository's tests?", ""],
  [
    "Review and save",
    "Check the settings below before you save. Open Trestle cannot verify the statements you confirm here.",
  ],
] as const;

function StepHead({ state }: { state: SetupState }) {
  const [title, about] = heads[state.step - 1]!;
  let lead: string = about;
  if (state.step === 1) {
    lead = state.destination ?? about;
  } else if (state.step === 2) {
    lead = state.rule ?? "";
  }
  return (
    <div className="page-head">
      <p className="visually-hidden">
        Step {state.step} of {steps.length}
      </p>
      <Heading of={`${state.phase} ${state.step}`}>{title}</Heading>
      {lead !== "" && (
        <p className="muted setup-lead" data-align="page">
          {lead}
        </p>
      )}
    </div>
  );
}

interface StepProps {
  state: SetupState;
  // questions are those of this step.
  questions: SetupQuestion[];
  ask: (name: string) => SetupQuestion | undefined;
  isTried: boolean;
  // provider is the one picked, which the state has a moment later.
  provider: string;
  valueOf: (question: SetupQuestion) => string;
  edit: (name: string, value: string) => void;
  checking: boolean;
  // pick sends an answer at once, because it decides what else is asked. With
  // ends it ends what was typed on the step.
  pick: (answers: Record<string, string>, ends?: boolean) => void;
  reload: () => void;
}

function ProviderStep({
  state,
  questions,
  ask,
  isTried,
  provider: picked,
  valueOf,
  edit,
  checking,
  pick,
  reload,
  keyInput,
  account,
}: StepProps & {
  keyInput: RefObject<HTMLInputElement | null>;
  // account is the ChatGPT account of a setup on a ChatGPT plan.
  account: ReactNode;
}) {
  const id = useId();
  const endpoint = ask("endpoint");
  const anyway = ask("anyway");
  const commits = questions.filter((question) =>
    ["base", "head"].includes(question.name),
  );
  const card = picked === "ollama-signin" ? "ollama-cloud" : picked;
  const missing = isTried && picked === "";
  // The servers that answer on this machine show on its card before a pick.
  const answering = (state.servers ?? []).filter((server) => server.models > 0);
  const found =
    answering.length > 0
      ? `Found ${answering.map((server) => server.name).join(", ")}`
      : "";
  const tagOf = (key: string) => {
    if (key === "local" && found !== "") {
      return found;
    }
    if (key === card) {
      return "Selected";
    }
    return key === state.current ? "Current" : "";
  };
  const aboutOf = (provider: SetupProvider) =>
    provider.key === "local" && found !== ""
      ? answering
          .map(
            (server) =>
              `${server.name} is running at ${server.endpoint} with ${plural(server.models, "model", "models")}.`,
          )
          .join(" ")
      : provider.about;
  return (
    <>
      {state.scanner && (
        <Problem
          problem={state.scanner}
          quiet
          checking={checking}
          onAgain={reload}
        />
      )}
      {commits.length > 0 && (
        <section className="card" aria-labelledby={`${id}-commits`}>
          <h2 id={`${id}-commits`} className="headline">
            What to compare
          </h2>
          {commits.map((question) => (
            <TextField
              key={question.name}
              question={question}
              value={valueOf(question)}
              problem={problemOf(question, isTried, valueOf(question))}
              onChange={(value) => edit(question.name, value)}
            />
          ))}
        </section>
      )}
      <fieldset
        className="providers"
        aria-describedby={missing ? `${id}-missing` : undefined}
        data-align="page"
      >
        <legend className="visually-hidden">Where the models run</legend>
        {(state.providers ?? []).map((provider) => (
          <label key={provider.key} className="provider">
            <span className="provider-head">
              <input
                type="radio"
                name={`${id}-provider`}
                checked={provider.key === card}
                aria-invalid={missing}
                onChange={() => pick({ provider: provider.key })}
              />
              <span className="headline">{provider.name}</span>
              {tagOf(provider.key) !== "" && (
                <span className="tag">{tagOf(provider.key)}</span>
              )}
            </span>
            <span>{aboutOf(provider)}</span>
            <span className="caption">{provider.detail}</span>
          </label>
        ))}
      </fieldset>
      {missing && (
        <FieldError id={`${id}-missing`} text="Choose where the models run." />
      )}
      {(state.routes ?? []).length > 0 && (
        <fieldset className="card setup-group">
          <legend className="headline">
            How should Open Trestle reach Ollama Cloud?
          </legend>
          <div className="options">
            {state.routes?.map((route) => (
              <label key={route.value} className="option">
                <input
                  type="radio"
                  name={`${id}-route`}
                  checked={route.value === picked}
                  onChange={() => pick({ provider: route.value })}
                />
                <span className="option-text">{route.label}</span>
              </label>
            ))}
          </div>
        </fieldset>
      )}
      {endpoint && (
        <ServerChoice
          label="Where is the model server?"
          servers={state.servers ?? []}
          value={valueOf(endpoint)}
          problem={problemOf(endpoint, isTried, undefined, "Choose a server.")}
          checking={checking}
          onPick={(value) => pick({ endpoint: value })}
          onAgain={reload}
        />
      )}
      {card !== "" && card !== state.provider && (
        <p className="muted" role="status">
          {picked === "local"
            ? "Looking for model servers on this machine…"
            : "Checking…"}
        </p>
      )}
      {state.key && (
        <KeyField
          key={state.key.variable}
          setupKey={state.key}
          input={keyInput}
        />
      )}
      {account}
      {state.hint && (
        <Problem
          problem={state.hint}
          quiet
          checking={checking}
          onAgain={reload}
        />
      )}
      {anyway && (
        <section className="card" aria-label="Without the secret scanner">
          <SwitchField
            label={anyway.label}
            checked={valueOf(anyway) === "yes"}
            problem={problemOf(
              anyway,
              isTried,
              undefined,
              "Turn this on to continue without the scanner.",
            )}
            onChange={(on) => pick({ anyway: on ? "yes" : "no" }, false)}
          />
        </section>
      )}
    </>
  );
}

// KeyField takes an API key. The input is cleared when its text is sent, and
// its text is never kept in the page.
function KeyField({
  setupKey,
  input,
  saving = "with the setup",
}: {
  setupKey: SetupKey;
  input: RefObject<HTMLInputElement | null>;
  saving?: string;
}) {
  const id = useId();
  const [again, setAgain] = useState(false);
  const entered = setupKey.entered ?? 0;
  useEffect(() => setAgain(false), [entered]);
  useEffect(() => {
    if (again) {
      input.current?.focus();
    }
  }, [again, input]);
  if (setupKey.set && saving === "with the setup") {
    return (
      <section className="card setup-key" aria-labelledby={`${id}-title`}>
        <h2 id={`${id}-title`} className="label">
          {setupKey.provider} API key
        </h2>
        <p className="setup-note">
          <CheckIcon className="tone-ok" />
          <span>
            <code>{setupKey.variable}</code> is set ({setupKey.set}).
          </span>
        </p>
      </section>
    );
  }
  if (entered > 0 && !again && !setupKey.problem) {
    return (
      <section className="card setup-key" aria-labelledby={`${id}-title`}>
        <h2 id={`${id}-title`} className="label">
          {setupKey.provider} API key
        </h2>
        <p className="setup-note">
          <CheckIcon className="tone-ok" />
          <span>
            You entered a key of {plural(entered, "character", "characters")}
            {setupKey.ending && `, ending in ${setupKey.ending}`}.
          </span>
        </p>
        {setupKey.checked && (
          <p className={setupKey.warning ? "tone-medium" : "caption"}>
            {setupKey.checked}
          </p>
        )}
        <div>
          <button
            type="button"
            className="button"
            onClick={() => setAgain(true)}
          >
            Enter another key
          </button>
        </div>
      </section>
    );
  }
  const problem = setupKey.problem ?? "";
  return (
    <section className="card setup-key" aria-label="API key">
      {setupKey.unusable && (
        <p className="setup-note tone-medium">
          <AlertIcon />
          <span>{sentence(setupKey.unusable)}. Enter it again here.</span>
        </p>
      )}
      <div className="field">
        <label className="label" htmlFor={id}>
          {setupKey.provider} API key
        </label>
        <input
          ref={input}
          id={id}
          className="input"
          type="password"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          data-1p-ignore
          data-lpignore="true"
          placeholder="Paste your key"
          aria-invalid={problem !== ""}
          aria-describedby={
            problem !== "" ? `${id}-error ${id}-help` : `${id}-help`
          }
        />
        {problem !== "" && <FieldError id={`${id}-error`} text={problem} />}
        <p id={`${id}-help`} className="caption">
          Saved in {setupKey.saves}{" "}
          {saving === "with the setup"
            ? "when you save the setup"
            : "when you press Save"}
          . It is never shown again.{" "}
          {saving === "with the setup" && (
            <>
              Instead, you can set the environment variable{" "}
              <code>{setupKey.variable}</code>, or leave this empty and run{" "}
              <code>{setupKey.later}</code> later.
            </>
          )}
        </p>
      </div>
    </section>
  );
}

function ModelsStep({
  state,
  questions,
  ask,
  isTried,
  valueOf,
  edit,
  checking,
  pick,
  reload,
  notes,
  signing,
  onSignin,
}: StepProps & {
  notes: SetupNote[];
  signing: boolean;
  onSignin: () => void;
}) {
  const id = useId();
  const finder = ask("generation-model");
  const checker = ask("verification-model");
  const second = ask("verification-endpoint");
  const others = questions.filter(
    (question) => !modelQuestions.includes(question.name),
  );
  const nothing = !state.problem && (state.finder ?? []).length === 0;
  return (
    <>
      <div className="pickers">
        {finder && (
          <ModelPicker
            title="Finder"
            about="Looks for problems in your change."
            models={state.finder ?? []}
            value={valueOf(finder)}
            problem={problemOf(
              finder,
              isTried,
              valueOf(finder),
              "Choose a model.",
            )}
            facts={state.finder_facts ?? []}
            onPick={(model) => pick({ "generation-model": model })}
            onType={(model) => edit("generation-model", model)}
          />
        )}
        {second && (
          <ServerChoice
            label="Where is the checker model's server?"
            servers={state.servers ?? []}
            value={valueOf(second)}
            problem={problemOf(second, isTried, undefined, "Choose a server.")}
            checking={checking}
            onPick={(value) => pick({ "verification-endpoint": value })}
            onAgain={reload}
          />
        )}
        {checker && (
          <ModelPicker
            title="Checker"
            about="Double-checks each finding."
            models={(state.same_models ? state.finder : state.checker) ?? []}
            value={valueOf(checker)}
            problem={problemOf(
              checker,
              isTried,
              valueOf(checker),
              "Choose a model.",
            )}
            facts={state.checker_facts ?? []}
            onPick={(model) => pick({ "verification-model": model })}
            onType={(model) => edit("verification-model", model)}
          />
        )}
      </div>
      <Notes notes={notes} />
      {state.signin && (
        <SigninCheck
          signin={state.signin}
          sending={signing}
          onSend={onSignin}
        />
      )}
      {nothing && finder && (
        <div>
          <button type="button" className="button" onClick={reload}>
            {checking ? "Reading the model list…" : "Read the model list again"}
          </button>
        </div>
      )}
      {others.length > 0 && (
        <section
          className="card setup-questions"
          aria-labelledby={`${id}-title`}
        >
          <h2 id={`${id}-title`} className="headline">
            About these models
          </h2>
          {others.map((question) =>
            question.kind === "yesno" ? (
              <SwitchField
                key={question.name}
                label={question.label}
                checked={valueOf(question) === "yes"}
                problem={problemOf(
                  question,
                  isTried,
                  undefined,
                  "Turn this on to continue, or choose another model.",
                )}
                onChange={(on) =>
                  pick({ [question.name]: on ? "yes" : "no" }, false)
                }
              />
            ) : (
              <TextField
                key={question.name}
                question={question}
                value={valueOf(question)}
                problem={problemOf(question, isTried, valueOf(question))}
                onChange={(value) => edit(question.name, value)}
              />
            ),
          )}
        </section>
      )}
    </>
  );
}

// SigninCheck says what the sign-in check sends and that it uses the Ollama
// plan, and sends its test message only when the button is pressed.
function SigninCheck({
  signin,
  sending,
  onSend,
}: {
  signin: SetupSignin;
  sending: boolean;
  onSend: () => void;
}) {
  const id = useId();
  let label = signin.result
    ? "Send the test message again"
    : "Send the test message";
  if (sending) {
    label = "Sending the test message…";
  }
  return (
    <section className="card setup-questions" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className="headline">
        Check the Ollama sign-in
      </h2>
      <p className="caption">{signin.about}</p>
      <div role="status">
        {signin.result && (
          <p className={signin.ok ? "setup-note" : "setup-note tone-medium"}>
            {signin.ok ? <CheckIcon className="tone-ok" /> : <AlertIcon />}
            <span>{signin.result}</span>
          </p>
        )}
      </div>
      {signin.commands && <Commands text={signin.commands.join("\n")} />}
      <div>
        <button
          type="button"
          className="button"
          aria-busy={sending}
          onClick={onSend}
        >
          {label}
        </button>
      </div>
    </section>
  );
}

function SpendingStep({ state, ask, isTried, valueOf, edit }: StepProps) {
  const id = useId();
  const limit = ask("spending-limit");
  const value = limit ? valueOf(limit) : "";
  const on = value !== "none";
  const problem = problemOf(limit, isTried);
  return (
    <section className="card" aria-label="Spending limit" data-align="page">
      {limit ? (
        <>
          <SwitchField
            label="Set a limit for this key"
            help="No new review starts once this month's total reaches the limit."
            checked={on}
            onChange={(next) =>
              edit(limit.name, next ? (limit.proposed ?? "") : "none")
            }
          />
          {on && (
            <div className="field">
              <label className="label" htmlFor={id}>
                {limit.label}
              </label>
              <div className="field-row">
                <span aria-hidden="true">$</span>
                <input
                  id={id}
                  className="input amount"
                  type="text"
                  inputMode="decimal"
                  autoComplete="off"
                  value={value}
                  aria-invalid={problem !== ""}
                  aria-describedby={
                    problem !== "" ? `${id}-error` : `${id}-about`
                  }
                  onChange={(event) => edit(limit.name, event.target.value)}
                />
              </div>
              {problem !== "" && (
                <FieldError id={`${id}-error`} text={problem} />
              )}
            </div>
          )}
        </>
      ) : (
        <p>{state.spending?.unset}</p>
      )}
      {limit && (
        <p id={`${id}-about`} className="caption">
          {state.spending?.about}
        </p>
      )}
    </section>
  );
}

function ChecksStep({ state, ask, valueOf, edit }: StepProps) {
  const checks = ask("checks");
  return (
    <>
      <section
        className="card"
        aria-label="Repository checks"
        data-align="page"
      >
        {checks && (
          <SwitchField
            label={checks.label}
            help="The repository checks run this repository's code. Turn them on only if you trust it."
            checked={valueOf(checks) === "yes"}
            onChange={(on) => edit(checks.name, on ? "yes" : "no")}
          />
        )}
      </section>
      {state.sandbox && (
        <div className="callout tone-box-medium" data-align="page">
          <p>{state.sandbox}</p>
        </div>
      )}
    </>
  );
}

function ReviewStep({
  state,
  questions,
  isTried,
  valueOf,
  edit,
  pick,
  probe,
  onProbe,
  fetching,
  onFetch,
}: StepProps & {
  probe: boolean;
  onProbe: (on: boolean) => void;
  fetching: boolean;
  onFetch: (question: string) => void;
}) {
  const groups = [...new Set(questions.map((question) => question.group))];
  const declarations = state.declarations ?? [];
  return (
    <>
      {groups.map((group) => (
        <section
          key={group ?? ""}
          className="card setup-questions"
          aria-label={group ?? "Privacy check period"}
          data-align="page"
        >
          {group && <h2 className="label">{sentence(group)}</h2>}
          {questions
            .filter((question) => question.group === group)
            .map((question) =>
              question.kind === "yesno" ? (
                <Recorded
                  key={question.name}
                  question={question}
                  page={questions.find(
                    (other) => other.group === group && other.fetched,
                  )}
                  checked={valueOf(question) === "yes"}
                  onChange={(on) =>
                    pick({ [question.name]: on ? "yes" : "no" }, false)
                  }
                />
              ) : (
                <TextField
                  key={question.name}
                  question={question}
                  value={valueOf(question)}
                  problem={problemOf(question, isTried, valueOf(question))}
                  action={
                    question.kind === "evidence" && (
                      <button
                        type="button"
                        className="button"
                        disabled={valueOf(question) === ""}
                        aria-label={`Fetch the page for ${group ?? question.label}`}
                        onClick={() => onFetch(question.name)}
                      >
                        {fetching ? "Fetching…" : "Fetch"}
                      </button>
                    )
                  }
                  onChange={(value) => edit(question.name, value)}
                />
              ),
            )}
        </section>
      ))}
      {declarations.length > 0 && (
        <section
          className="card"
          aria-labelledby="setup-declarations"
          data-align="page"
        >
          <h2 id="setup-declarations" className="headline">
            By saving, you confirm that
          </h2>
          {declarations.map((declaration) => (
            <div key={declaration.title} className="declaration">
              <h3 className="label">{sentence(declaration.title)}</h3>
              <ul className="bullets">
                {declaration.facts.map((fact) => (
                  <li key={fact}>{sentence(fact)}</li>
                ))}
              </ul>
              <p className="caption">Details: {declaration.doc}</p>
            </div>
          ))}
        </section>
      )}
      <section
        className="card"
        aria-labelledby="setup-summary"
        data-align="page"
      >
        <h2 id="setup-summary" className="headline">
          Summary
        </h2>
        <Rows rows={state.summary ?? []} />
      </section>
      {state.probe && (
        <section className="card" aria-label="Test requests" data-align="page">
          <SwitchField
            label="Test both models after saving"
            help={sentence(state.probe)}
            checked={probe}
            onChange={onProbe}
          />
        </section>
      )}
    </>
  );
}

// Recorded confirms a fetched page: the address it was read from, which a
// redirect may have changed, and the SHA-256 of what was read.
function Recorded({
  question,
  page,
  checked,
  onChange,
}: {
  question: SetupQuestion;
  page: SetupQuestion | undefined;
  checked: boolean;
  onChange: (on: boolean) => void;
}) {
  const from = page?.fetched_from ?? "";
  const moved = page !== undefined && from !== page.value;
  return (
    <div className="recorded">
      <dl className="rows">
        <div className="row">
          <dt>{moved ? "Redirected to" : "Address"}</dt>
          <dd className="mono-small">{from}</dd>
        </div>
        <div className="row">
          <dt>SHA-256</dt>
          <dd className="mono-small">{page?.fetched}</dd>
        </div>
        <div className="row">
          <dt>Size</dt>
          <dd>{plural(page?.fetched_bytes ?? 0, "byte", "bytes")}</dd>
        </div>
      </dl>
      <SwitchField
        label={question.label}
        help="The SHA-256 is a fingerprint of the exact page that was fetched, so the setup records which version you read. Read the page before you turn this on."
        checked={checked}
        onChange={onChange}
      />
    </div>
  );
}

function Saved({ state, control, problem, onClose }: PartProps) {
  const saved = state.saved;
  const checking = control.working === "reload";
  return (
    <div className="page narrow">
      <div className="page-head">
        <Heading of="saved">The setup is saved</Heading>
        <p className="muted" data-align="page">
          {saved?.ready
            ? "Reviews can run, but check the marked items below."
            : `Reviews cannot run yet: ${saved?.summary}. Fix the marked items, then check again.`}
        </p>
      </div>
      {problem}
      <section className="card" aria-label="Saved" data-align="page">
        <Rows rows={saved?.rows ?? []} />
      </section>
      <CheckList state={state} />
      <div className="actions" data-align="page">
        <button
          type="button"
          className="button"
          aria-busy={checking}
          onClick={() => void control.send({ action: "reload" })}
        >
          {checking ? "Checking…" : "Check again"}
        </button>
        <button
          type="button"
          className="button button-primary"
          onClick={onClose}
        >
          Go to Home
        </button>
      </div>
    </div>
  );
}

function CheckList({ state }: { state: SetupState }) {
  const checks = state.saved?.checks ?? [];
  if (checks.length === 0) {
    return null;
  }
  return (
    <section className="card" aria-labelledby="setup-checks" data-align="page">
      <h2 id="setup-checks" className="headline">
        Setup checks
      </h2>
      <p className="muted" role="status">
        {sentence(state.saved?.summary ?? "")}
      </p>
      <Rows rows={checks} wide />
    </section>
  );
}

// Changes are the settings of a saved setup.
function Changes({ state, control, problem, onClose }: PartProps) {
  const [editing, setEditing] = useState("");
  const buttons = useRef<Partial<Record<string, HTMLButtonElement | null>>>({});
  const checking = control.working === "reload";
  return (
    <div className="page narrow">
      <div className="page-head">
        <button type="button" className="back-link" onClick={onClose}>
          <ArrowLeftIcon />
          Home
        </button>
        <Heading of="choose">Change setup</Heading>
        <p className="muted" data-align="page">
          The setup for this repository is saved in {state.folder}. Reviews run
          on {state.destination}.
        </p>
      </div>
      {problem}
      {state.notice && (
        <div
          className={
            state.notice.warning
              ? "callout tone-box-medium"
              : "callout tone-box-ok"
          }
          role="status"
          data-align="page"
        >
          <p>{state.notice.text}</p>
        </div>
      )}
      <section className="card group" aria-label="Settings" data-align="page">
        {(state.changes ?? []).map((change) => (
          <div key={change.setting} className="setting setup-change">
            <div className="setting-text">
              <h2 className="label">{change.label}</h2>
              <p className="muted">{change.value}</p>
            </div>
            <button
              ref={(button) => {
                buttons.current[change.setting] = button;
              }}
              type="button"
              className="button"
              aria-expanded={
                change.setting === "route"
                  ? undefined
                  : editing === change.setting
              }
              aria-label={`Change: ${change.label}`}
              onClick={() => {
                if (change.setting === "route") {
                  void control.send({
                    action: "change",
                    setting: "route",
                    value: "",
                  });
                } else {
                  setEditing(editing === change.setting ? "" : change.setting);
                }
              }}
            >
              Change
            </button>
            {editing === change.setting && (
              <ChangeEditor
                key={change.setting}
                state={state}
                change={change}
                control={control}
                onDone={() => {
                  buttons.current[change.setting]?.focus();
                  setEditing("");
                }}
              />
            )}
          </div>
        ))}
      </section>
      {state.chatgpt && (
        <ChatGPTSignIn
          chat={state.chatgpt}
          revision={state.revision}
          working={control.working}
          problem=""
          others={false}
          send={control.send}
        />
      )}
      <p className="caption" data-align="page">
        Changing the provider or the models creates a new setup in a new folder.
        The current setup stays as it is, and reviews use the new one once you
        save it.
      </p>
      {state.sandbox && (
        <div className="callout tone-box-medium" data-align="page">
          <p>{state.sandbox}</p>
        </div>
      )}
      <CheckList state={state} />
      <div className="actions" data-align="page">
        <button
          type="button"
          className="button"
          aria-busy={checking}
          onClick={() => void control.send({ action: "reload" })}
        >
          {checking ? "Checking…" : "Run the setup checks"}
        </button>
        <button type="button" className="button" onClick={onClose}>
          Done
        </button>
      </div>
    </div>
  );
}

function ChangeEditor({
  state,
  change,
  control,
  onDone,
}: {
  state: SetupState;
  change: SetupChange;
  control: SetupControl;
  onDone: () => void;
}) {
  const [value, setValue] = useState(change.proposed ?? "");
  const id = useId();
  const keyInput = useRef<HTMLInputElement>(null);
  const save = async (next: string) => {
    if (control.working !== "") {
      return;
    }
    // An empty amount keeps the limit; only the button removes it.
    if (next.trim() === "") {
      onDone();
      return;
    }
    const answer = await control.send({
      action: "change",
      setting: change.setting,
      value: next,
    });
    if (answer && !answer.notice?.warning) {
      onDone();
    }
  };
  const saveKey = async () => {
    const key = keyInput.current?.value ?? "";
    if (!keyInput.current || key.trim() === "" || control.working !== "") {
      keyInput.current?.focus();
      return;
    }
    keyInput.current.value = "";
    const answer = await control.send({ action: "key", key });
    if (answer && !answer.key?.problem) {
      onDone();
    } else {
      keyInput.current?.focus();
    }
  };
  return (
    <form
      className="setup-editor"
      autoComplete="off"
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        void (change.setting === "key" ? saveKey() : save(value));
      }}
    >
      {change.setting === "key" && state.key && (
        <KeyField setupKey={state.key} input={keyInput} saving="at once" />
      )}
      {change.setting === "spending" && (
        <div className="field">
          <label className="label" htmlFor={id}>
            {change.question}
          </label>
          <div className="field-row">
            <span aria-hidden="true">$</span>
            <input
              id={id}
              className="input amount"
              type="text"
              inputMode="decimal"
              autoComplete="off"
              value={value}
              onChange={(event) => setValue(event.target.value)}
            />
          </div>
        </div>
      )}
      {change.setting === "checks" && (
        <SwitchField
          label={change.question ?? ""}
          checked={value === "yes"}
          onChange={(on) => setValue(on ? "yes" : "no")}
        />
      )}
      <div className="actions">
        <button type="submit" className="button button-primary">
          {control.working === "" ? "Save" : "Saving…"}
        </button>
        {change.setting === "spending" && change.value !== "none" && (
          <button
            type="button"
            className="button"
            onClick={() => void save("none")}
          >
            Remove the limit
          </button>
        )}
        <button type="button" className="button" onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}
