import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { takeToken } from "./api";
import { App } from "./App";
import type { Home, SetupChatGPT, SetupQuestion, SetupState } from "./types";

const secret = "synthetic-key-for-this-test";

const unset: Home = {
  title: "ledger",
  ready: false,
  change: "main → main · 0 commits",
  rows: [
    {
      label: "Setup",
      value: "none yet",
      state: "fail",
      next: ["trestle init"],
    },
  ],
  history: [],
};
const ready: Home = {
  ...unset,
  ready: true,
  rows: [{ label: "Setup", value: "~/setup", state: "ok" }],
};

const setupKey = {
  variable: "OPEN_TRESTLE_PROVIDER_OPENROUTER",
  provider: "OpenRouter",
  saves: "~/credentials (owner-only)",
  later: "trestle keys set OPEN_TRESTLE_PROVIDER_OPENROUTER",
};

function steps(rest: Partial<SetupState> = {}): SetupState {
  return {
    session: "s1",
    revision: 1,
    phase: "steps",
    step: 1,
    repository: "~/ledger",
    folder: "~/setup",
    providers: [
      { key: "openrouter", name: "OpenRouter", about: "Many", detail: "Pay" },
      { key: "local", name: "This machine", about: "Yours", detail: "Free" },
    ],
    rule: "The checker must be a different model from the finder.",
    ...rest,
  };
}
const openrouter: Partial<SetupState> = {
  provider: "openrouter",
  destination: "A review sends the selected source to OpenRouter.",
  key: setupKey,
};

function question(
  step: number,
  name: string,
  rest: Partial<SetupQuestion> = {},
): SetupQuestion {
  return { step, name, kind: "text", label: name, value: "", ...rest };
}
const pair = (finder = "", checker = "", rest: Partial<SetupQuestion> = {}) => [
  question(2, "generation-model", { value: finder, missing: finder === "" }),
  question(2, "verification-model", {
    value: checker,
    missing: checker === "",
    ...rest,
  }),
];
const models = Array.from({ length: 50 }, (_, index) => ({
  id: `vendor/model-${index}`,
  family: index === 0 ? "Qwen" : "",
  price: "up to $1.00 in / $2.00 out per million tokens",
}));

interface Sent {
  path: string;
  body: Record<string, unknown>;
}

type Answer = SetupState | null | { error: string; status: number };

// serve answers the setup requests in the order they come and returns what
// was sent.
function serve(
  current: SetupState | null,
  answers: Answer[],
  home: Home | (() => Home) = unset,
) {
  const sent: Sent[] = [];
  let state = current;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const path = String(input).split("?")[0] ?? "";
      const reply = (body: unknown, status = 200) =>
        ({
          ok: status < 300,
          status,
          json: async () => body,
        }) as Response;
      if (!path.startsWith("/api/setup")) {
        const data: Record<string, unknown> = {
          "/api/home": typeof home === "function" ? home() : home,
          "/api/doctor": [],
          "/api/reviews/current": { id: "" },
          "/api/discussions": { turns: [] },
        };
        return reply(data[path] ?? {});
      }
      if (init.method !== "POST") {
        return reply({ setup: state });
      }
      const { session, ...body } = init.body
        ? JSON.parse(String(init.body))
        : {};
      expect(session).toBe(path === "/api/setup" ? undefined : state?.session);
      sent.push({ path: path.replace("/api/setup", ""), body });
      if (path === "/api/setup/cancel") {
        state = null;
        return reply({ setup: null });
      }
      const answer = answers.shift() ?? state;
      if (answer && "error" in answer) {
        return reply({ error: answer.error }, answer.status);
      }
      state = answer;
      return reply({ setup: state });
    }),
  );
  return sent;
}

async function open() {
  render(<App hasToken />);
  return await screen.findByRole("heading", { level: 1 });
}

const press = (name: string | RegExp) =>
  fireEvent.click(screen.getByRole("button", { name }));

beforeEach(() => {
  window.history.replaceState(null, "", `/#token=${"ab".repeat(32)}`);
  takeToken();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("starting a setup", () => {
  it("opens at once on a page of its own, and a reload goes on with the same session", async () => {
    const sent = serve(null, [steps()]);
    const { unmount } = render(<App hasToken />);
    const heading = await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(sent).toEqual([{ path: "", body: {} }]);
    expect(screen.getByRole("listitem", { current: "step" })).toHaveTextContent(
      "Where models run",
    );
    expect(screen.getByText("ledger")).toBeInTheDocument();
    expect(screen.queryByRole("navigation")).toBeNull();
    expect(screen.queryByRole("button", { name: /^Search/ })).toBeNull();
    unmount();
    render(<App hasToken />);
    await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    expect(sent).toEqual([{ path: "", body: {} }]);
  });

  it("starts again with the button once canceled, with the terminal command as the alternative", async () => {
    const sent = serve(null, [steps(), steps({ session: "s2" })]);
    await open();
    await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    press("Cancel");
    expect(
      await screen.findByRole("button", { name: "Set up this repository" }),
    ).toBeInTheDocument();
    expect(screen.getByText("trestle init")).toBeInTheDocument();
    expect(sent.map((item) => item.path)).toEqual(["", "/cancel"]);
    press("Set up this repository");
    await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    expect(sent.map((item) => item.path)).toEqual(["", "/cancel", ""]);
  });

  it("says why the first setup could not start, and tries again", async () => {
    const sent = serve(null, [
      {
        error: "a setup is already in progress, perhaps in another window",
        status: 409,
      },
      steps(),
    ]);
    await open();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "A setup is already in progress",
    );
    press("Try again");
    await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    expect(sent.map((item) => item.path)).toEqual(["", ""]);
  });

  it("starts no session for a repository that has a setup", async () => {
    const sent = serve(null, [steps()], ready);
    await open();
    await screen.findByRole("button", { name: "Review this branch" });
    await act(async () => {
      await new Promise((done) => setTimeout(done, 20));
    });
    expect(sent).toEqual([]);
  });

  it("says why a setup cannot start", async () => {
    serve(
      null,
      [
        {
          error: "a review is running. Open the setup when it has finished",
          status: 409,
        },
      ],
      ready,
    );
    await open();
    fireEvent.click(
      await screen.findByRole("button", { name: "Change setup" }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "A review is running.",
    );
  });

  it("goes on with a change of the setup after a reload, in the sidebar's frame, and can cancel it", async () => {
    const sent = serve(steps(openrouter), [], ready);
    await open();
    expect(
      await screen.findByText(
        "A review sends the selected source to OpenRouter.",
      ),
    ).toBeInTheDocument();
    const title = "Where should the two models run?";
    await waitFor(() =>
      expect(screen.getByRole("heading", { name: title })).toHaveFocus(),
    );
    press("Home");
    const again = await screen.findByRole("button", {
      name: "Continue the setup",
    });
    expect(screen.getByRole("main")).toHaveFocus();
    fireEvent.click(again);
    await waitFor(() =>
      expect(screen.getByRole("heading", { name: title })).toHaveFocus(),
    );
    expect(screen.getByRole("navigation", { name: "Main" })).toBeVisible();
    press("Cancel");
    expect(
      await screen.findByRole("button", { name: "Review this branch" }),
    ).toBeInTheDocument();
    expect(sent.map((item) => item.path)).toEqual(["/cancel"]);
  });

  it("waits for a request that was at work before a reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    serve(steps({ busy: true }), []);
    await open();
    expect(await screen.findByText("Working on it…")).toBeInTheDocument();
    serve(steps({ revision: 2, step: 2, questions: pair() }), []);
    await act(() => vi.advanceTimersByTimeAsync(1100));
    expect(
      screen.getByRole("heading", { name: "Which two models should review?" }),
    ).toBeInTheDocument();
  });
});

describe("where the models run", () => {
  it("needs a provider, and sends the pick at once", async () => {
    const sent = serve(steps(), [
      steps(),
      steps({ revision: 2, ...openrouter }),
    ]);
    await open();
    await screen.findByText("Nothing is saved until the last step.");
    press("Continue to models");
    expect(
      await screen.findByText("Choose where the models run."),
    ).toBeInTheDocument();
    const radio = screen.getByRole("radio", { name: /OpenRouter/ });
    await waitFor(() => expect(radio).toHaveFocus());
    expect(radio).toHaveAttribute("aria-invalid", "true");
    fireEvent.click(radio);
    expect(await screen.findByLabelText("OpenRouter API key")).toHaveAttribute(
      "type",
      "password",
    );
    expect(sent[1]).toEqual({
      path: "/answers",
      body: { revision: 1, step: 1, answers: { provider: "openrouter" } },
    });
  });

  it("posts the key once and keeps none of it in the page", async () => {
    const entered = steps({
      ...openrouter,
      revision: 2,
      key: { ...setupKey, entered: secret.length },
    });
    const sent = serve(steps(openrouter), [
      entered,
      steps({ ...openrouter, revision: 3, step: 2, questions: pair() }),
    ]);
    await open();
    const input = await screen.findByLabelText("OpenRouter API key");
    expect(input).toHaveAttribute("autocomplete", "off");
    fireEvent.input(input, { target: { value: secret } });
    press("Continue to models");
    expect(input).toHaveValue("");
    const heading = await screen.findByRole("heading", {
      name: "Which two models should review?",
    });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(sent).toEqual([
      { path: "/key", body: { revision: 1, key: secret } },
      { path: "/answers", body: { revision: 2, step: 2, answers: {} } },
    ]);
    expect(document.documentElement.outerHTML).not.toContain(secret);
    for (const stored of [window.localStorage, window.sessionStorage]) {
      expect(JSON.stringify({ ...stored })).not.toContain(secret);
    }
    expect(document.cookie + window.location.href).not.toContain(secret);
  });

  it("ties a refused key's problem to the empty input", async () => {
    const sent = serve(steps(openrouter), [
      steps({
        ...openrouter,
        revision: 2,
        key: { ...setupKey, problem: "OpenRouter refused this key." },
      }),
    ]);
    await open();
    fireEvent.input(await screen.findByLabelText("OpenRouter API key"), {
      target: { value: secret },
    });
    press("Continue to models");
    await screen.findByText("OpenRouter refused this key.");
    const input = screen.getByLabelText("OpenRouter API key");
    expect(input).toHaveFocus();
    expect(input).toHaveValue("");
    expect(input).toHaveAccessibleDescription(/OpenRouter refused this key/);
    expect(sent).toHaveLength(1);
  });

  it("says why a saved key cannot be used, and takes another one", async () => {
    const unusable = "the saved key cannot be used: broader permissions";
    const sent = serve(
      steps({ ...openrouter, key: { ...setupKey, unusable } }),
      [
        steps({
          ...openrouter,
          revision: 2,
          key: { ...setupKey, unusable, entered: secret.length },
        }),
        steps({ ...openrouter, revision: 3, step: 2, questions: pair() }),
      ],
    );
    await open();
    expect(
      await screen.findByText(/^The saved key cannot be used/),
    ).toBeVisible();
    fireEvent.input(screen.getByLabelText("OpenRouter API key"), {
      target: { value: secret },
    });
    press("Continue to models");
    await screen.findByRole("heading", { name: /Which two models/ });
    expect(sent.map((item) => item.path)).toEqual(["/key", "/answers"]);
  });

  it("goes to a server that has to be picked", async () => {
    const server = {
      name: "Ollama",
      endpoint: "http://127.0.0.1:1/v1",
      models: 0,
    };
    serve(
      steps({
        provider: "local",
        servers: [server],
        questions: [question(1, "endpoint", { missing: true })],
      }),
      [],
    );
    await open();
    await screen.findByText("Not answering");
    press("Continue to models");
    const radio = screen.getByRole("radio", { name: /^Ollama/ });
    await waitFor(() => expect(radio).toHaveFocus());
    expect(radio).toHaveAccessibleDescription("Choose a server.");
  });

  it("asks for no key that is already set, and takes another one", async () => {
    serve(
      steps({
        ...openrouter,
        key: { ...setupKey, set: "from the environment" },
      }),
      [],
    );
    const { unmount } = render(<App hasToken />);
    expect(
      await screen.findByText(/is set \(from the environment\)/),
    ).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Paste your key")).toBeNull();
    unmount();
    serve(steps({ ...openrouter, key: { ...setupKey, entered: 11 } }), []);
    const shown = render(<App hasToken />);
    expect(
      await screen.findByText("You entered a key of 11 characters."),
    ).toBeInTheDocument();
    shown.unmount();
    serve(
      steps({
        ...openrouter,
        key: { ...setupKey, entered: 12, ending: "9f2c" },
      }),
      [],
    );
    render(<App hasToken />);
    expect(
      await screen.findByText(
        "You entered a key of 12 characters, ending in 9f2c.",
      ),
    ).toBeInTheDocument();
    press("Enter another key");
    expect(screen.getByPlaceholderText("Paste your key")).toHaveValue("");
    expect(screen.getByPlaceholderText("Paste your key")).toHaveFocus();
  });

  it("shows the servers found and takes another address", async () => {
    const server = {
      name: "Ollama",
      endpoint: "http://127.0.0.1:11434/v1",
      models: 4,
    };
    const local = steps({
      provider: "local",
      servers: [server],
      questions: [question(1, "endpoint", { value: server.endpoint })],
    });
    const sent = serve(local, [
      {
        ...local,
        revision: 2,
        questions: [
          question(1, "endpoint", {
            value: "http://localhost:1/v1",
            missing: true,
            problem: "Use the numeric address 127.0.0.1.",
          }),
        ],
      },
    ]);
    await open();
    expect(await screen.findByText("Found Ollama")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /^Ollama/ })).toBeChecked();
    fireEvent.click(screen.getByLabelText("Another address on this machine"));
    fireEvent.change(screen.getByLabelText("Server API address"), {
      target: { value: "http://localhost:1/v1" },
    });
    press("Use this address");
    expect(
      await screen.findByText("Use the numeric address 127.0.0.1."),
    ).toBeInTheDocument();
    expect(sent[0]?.body.answers).toEqual({
      endpoint: "http://localhost:1/v1",
    });
  });

  it("shows the servers found on this machine before a pick", async () => {
    const sent = serve(
      steps({
        servers: [
          { name: "Ollama", endpoint: "http://127.0.0.1:11434/v1", models: 4 },
          { name: "vLLM", endpoint: "http://127.0.0.1:8000/v1", models: 0 },
        ],
      }),
      [],
    );
    await open();
    const card = (
      await screen.findByRole("radio", { name: /This machine/ })
    ).closest("label")!;
    expect(within(card).getByText("Found Ollama")).toBeInTheDocument();
    expect(
      within(card).getByText(
        "Ollama is running at http://127.0.0.1:11434/v1 with 4 models.",
      ),
    ).toBeInTheDocument();
    expect(within(card).getByRole("radio")).not.toBeChecked();
    expect(screen.queryByText("Selected")).toBeNull();
    expect(sent).toEqual([]);
  });

  it("shows the command for what the browser cannot do and checks again", async () => {
    const sent = serve(
      steps({
        step: 2,
        provider: "ollama-cloud",
        problem: {
          text: "your local Ollama lists 0 Ollama Cloud models.",
          commands: ["ollama signin"],
          again: true,
        },
      }),
      [steps({ revision: 2, step: 2, questions: pair() })],
    );
    await open();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Your local Ollama lists 0");
    expect(within(alert).getByText("ollama signin")).toBeInTheDocument();
    press("Check again");
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(sent[0]).toEqual({ path: "/reload", body: { revision: 1 } });
  });
});

describe("the models", () => {
  const listed = { ...openrouter, step: 2, finder: models, checker: models };

  it("searches the list and sends each pick", async () => {
    const sent = serve(steps({ ...listed, questions: pair() }), [
      steps({ ...listed, revision: 2, questions: pair("vendor/model-49") }),
      steps({
        ...listed,
        revision: 3,
        questions: pair("vendor/model-49", "other/exact"),
        notes: [{ step: 2, text: "Note: used exactly as typed." }],
      }),
    ]);
    await open();
    const finder = await screen.findByRole("region", { name: "Finder" });
    expect(within(finder).getByText(/^10 more/)).toBeInTheDocument();
    const search = within(finder).getByLabelText("Search, or type an exact ID");
    fireEvent.change(search, { target: { value: "QWEN" } });
    expect(within(finder).getAllByRole("radio")).toHaveLength(1);
    fireEvent.change(search, { target: { value: "model-49" } });
    fireEvent.click(within(finder).getByRole("radio"));
    expect(
      await within(finder).findByText("vendor/model-49", { selector: "code" }),
    ).toBeInTheDocument();
    const checker = screen.getByRole("region", { name: "Checker" });
    fireEvent.change(
      within(checker).getByLabelText("Search, or type an exact ID"),
      { target: { value: "other/exact" } },
    );
    press("Use “other/exact” exactly as typed");
    expect(
      await screen.findByText("Note: used exactly as typed."),
    ).toBeInTheDocument();
    expect(sent.map((item) => item.body.answers)).toEqual([
      { "generation-model": "vendor/model-49" },
      { "verification-model": "other/exact" },
    ]);
  });

  it("ties a refused pair to the checker and stays on the step", async () => {
    const refused = steps({
      ...listed,
      revision: 2,
      questions: pair("vendor/model-1", "vendor/model-1", {
        missing: true,
        problem: "That is the same model as the finder.",
      }),
    });
    serve({ ...refused, revision: 1 }, [refused]);
    await open();
    const checker = await screen.findByRole("region", { name: "Checker" });
    press("Continue to spending limit");
    const search = within(checker).getByLabelText(
      "Search, or type an exact ID",
    );
    await waitFor(() => expect(search).toHaveFocus());
    expect(search).toHaveAccessibleDescription(
      "That is the same model as the finder.",
    );
  });

  it("sends what it proposes for a missing answer", async () => {
    const sent = serve(
      steps({
        ...listed,
        questions: [
          ...pair("a/one", "b/two"),
          question(2, "context-tokens", { value: "131072", missing: true }),
          question(2, "output-tokens", { missing: true }),
        ],
      }),
      [steps({ revision: 2, step: 3 })],
    );
    await open();
    fireEvent.change(await screen.findByLabelText("output-tokens"), {
      target: { value: "8192" },
    });
    press("Continue to spending limit");
    await screen.findByRole("heading", {
      name: "Do you want a spending limit?",
    });
    expect(sent[0]?.body).toEqual({
      revision: 1,
      step: 3,
      answers: { "context-tokens": "131072", "output-tokens": "8192" },
    });
  });

  const open2 = [
    question(2, "context-tokens", { value: "131072", missing: true }),
    question(2, "output-tokens", { missing: true }),
  ];

  it("sends no proposal with another model, and drops what was typed", async () => {
    const sent = serve(
      steps({ ...listed, questions: [...pair("a/one", "b/two"), ...open2] }),
      [
        steps({
          ...listed,
          revision: 2,
          questions: [...pair("a/one", "vendor/model-3"), ...open2],
        }),
      ],
    );
    await open();
    fireEvent.change(await screen.findByLabelText("output-tokens"), {
      target: { value: "8192" },
    });
    const checker = screen.getByRole("region", { name: "Checker" });
    fireEvent.click(
      within(checker).getAllByRole("radio", { name: /model-3/ })[0]!,
    );
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.body.answers).toEqual({
      "verification-model": "vendor/model-3",
    });
    expect(await screen.findByLabelText("output-tokens")).toHaveValue("");
  });

  it("sends no proposal with Back or a step link", async () => {
    for (const name of ["Back", "Where models run"]) {
      const sent = serve(
        steps({ ...listed, questions: [...pair("a/one", "b/two"), ...open2] }),
        [steps({ ...openrouter, revision: 2 })],
      );
      const { unmount } = render(<App hasToken />);
      fireEvent.change(await screen.findByLabelText("output-tokens"), {
        target: { value: "8192" },
      });
      press(name);
      await screen.findByRole("heading", {
        name: "Where should the two models run?",
      });
      expect(sent[0]?.body.answers).toEqual({ "output-tokens": "8192" });
      unmount();
    }
  });

  it("sends only the commits with another provider", async () => {
    const commits = [
      question(1, "base", { missing: true, value: "main" }),
      question(1, "endpoint", {
        missing: true,
        value: "http://127.0.0.1:1/v1",
      }),
    ];
    const sent = serve(
      steps({ provider: "local", servers: [], questions: commits }),
      [steps({ ...openrouter, revision: 2 })],
    );
    await open();
    fireEvent.change(await screen.findByLabelText("base"), {
      target: { value: "release" },
    });
    fireEvent.click(screen.getByRole("radio", { name: /OpenRouter/ }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.body.answers).toEqual({
      base: "release",
      provider: "openrouter",
    });
  });

  it("picks an exact ID or the only match with Enter, never part of one", async () => {
    const sent = serve(steps({ ...listed, questions: pair() }), []);
    await open();
    const finder = await screen.findByRole("region", { name: "Finder" });
    const search = within(finder).getByLabelText("Search, or type an exact ID");
    for (const part of ["vendor/mod", "nothing-like-it"]) {
      fireEvent.change(search, { target: { value: part } });
      fireEvent.keyDown(search, { key: "Enter" });
    }
    expect(sent).toHaveLength(0);
    for (const id of ["vendor/model-1", "model-49"]) {
      fireEvent.change(search, { target: { value: id } });
      fireEvent.keyDown(search, { key: "Enter" });
    }
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent.map((item) => item.body.answers)).toEqual([
      { "generation-model": "vendor/model-1" },
      { "generation-model": "vendor/model-49" },
    ]);
  });

  it("offers the checker no models of the finder's server", async () => {
    const own = { ...listed, questions: pair("a/one") };
    serve(steps({ ...own, checker: undefined, same_models: true }), []);
    const { unmount } = render(<App hasToken />);
    const checker = () => screen.findByRole("region", { name: "Checker" });
    expect(within(await checker()).getAllByRole("radio")).not.toHaveLength(0);
    unmount();
    serve(steps({ ...own, checker: undefined }), []);
    render(<App hasToken />);
    expect(within(await checker()).queryAllByRole("radio")).toEqual([]);
    expect(within(await checker()).getByLabelText("Model ID")).toBeVisible();
  });

  it("takes the IDs typed without a list with Continue", async () => {
    const sent = serve(steps({ ...openrouter, step: 2, questions: pair() }), [
      steps({ revision: 2, step: 3 }),
    ]);
    await open();
    const [finder, checker] = await screen.findAllByLabelText("Model ID");
    fireEvent.change(finder!, { target: { value: "a/one" } });
    fireEvent.change(checker!, { target: { value: "b/two" } });
    press("Continue to spending limit");
    await screen.findByRole("heading", { name: /spending limit/ });
    expect(sent[0]?.body.answers).toEqual({
      "generation-model": "a/one",
      "verification-model": "b/two",
    });
  });

  it("checks the Ollama sign-in only when asked, after saying what it sends", async () => {
    const cloud = ["a:cloud", "b:cloud"].map((id) => ({ id }));
    const about =
      'The check sends one test message, "Reply with OK", to a:cloud. It counts toward the usage of your Ollama plan.';
    const signin = {
      step: 2,
      provider: "ollama-cloud",
      route: "ollama-signin",
      finder: cloud,
      same_models: true,
      questions: pair("a:cloud", "b:cloud"),
    };
    const sent = serve(steps({ ...signin, signin: { about } }), [
      steps({
        ...signin,
        revision: 2,
        signin: {
          about,
          result: "Ollama on this machine is not signed in to Ollama Cloud.",
          commands: ["ollama signin"],
        },
      }),
      steps({
        ...signin,
        revision: 3,
        signin: { about, result: "Ollama is signed in.", ok: true },
      }),
    ]);
    await open();
    const check = await screen.findByRole("region", {
      name: "Check the Ollama sign-in",
    });
    expect(within(check).getByText(about)).toBeInTheDocument();
    expect(sent).toEqual([]);
    fireEvent.click(
      within(check).getByRole("button", { name: "Send the test message" }),
    );
    expect(
      await within(check).findByText(
        "Ollama on this machine is not signed in to Ollama Cloud.",
      ),
    ).toBeInTheDocument();
    expect(within(check).getByText("ollama signin")).toBeInTheDocument();
    fireEvent.click(
      within(check).getByRole("button", {
        name: "Send the test message again",
      }),
    );
    expect(
      await within(check).findByText("Ollama is signed in."),
    ).toBeInTheDocument();
    expect(sent).toEqual([
      { path: "/signin", body: { revision: 1 } },
      { path: "/signin", body: { revision: 2 } },
    ]);
  });

  it("reads a list again that could not be read", async () => {
    const sent = serve(
      steps({
        ...openrouter,
        step: 2,
        questions: pair(),
        notes: [{ step: 2, text: "Could not read the list.", warning: true }],
      }),
      [],
    );
    await open();
    fireEvent.click(
      await screen.findByRole("button", { name: "Read the model list again" }),
    );
    await waitFor(() => expect(sent[0]?.path).toBe("/reload"));
    expect(screen.getAllByLabelText("Model ID")).toHaveLength(2);
  });
});

describe("the last steps", () => {
  const last: Partial<SetupState> = {
    ...openrouter,
    step: 5,
    summary: [{ label: "Finder", value: "a/one", state: "ok" }],
    declarations: [
      {
        title: "sending your source",
        facts: ["each review sends <b>the</b> selected source to OpenRouter"],
        doc: "docs/remote-model-review.md",
      },
    ],
  };
  const saved = {
    ready: true,
    folder: "~/setup",
    summary: "3 passed",
    rows: [{ label: "Setup", value: "Saved", state: "ok" as const }],
    checks: [],
  };

  it("turns the spending limit off", async () => {
    const limit = question(3, "spending-limit", {
      label: "Spending limit for this key, USD per month",
      value: "20",
      proposed: "20",
    });
    const sent = serve(steps({ ...openrouter, step: 3, questions: [limit] }), [
      steps({ revision: 2, step: 4 }),
    ]);
    await open();
    const toggle = await screen.findByRole("switch");
    expect(screen.getByLabelText(limit.label)).toHaveValue("20");
    fireEvent.click(toggle);
    expect(screen.queryByLabelText(limit.label)).toBeNull();
    press("Continue to repository checks");
    await screen.findByRole("heading", { name: /run this repository's tests/ });
    expect(sent[0]?.body.answers).toEqual({ "spending-limit": "none" });
  });

  it("sends the answer about the repository checks", async () => {
    const checks = question(4, "checks", {
      kind: "yesno",
      label: "Run the tests?",
      value: "no",
    });
    const sent = serve(steps({ ...openrouter, step: 4, questions: [checks] }), [
      steps({ ...last, revision: 2 }),
    ]);
    await open();
    fireEvent.click(
      await screen.findByRole("switch", { name: "Run the tests?" }),
    );
    press("Continue to review");
    await screen.findByRole("button", { name: "Confirm and save" });
    expect(sent[0]?.body.answers).toEqual({ checks: "yes" });
  });

  it("goes back to a step that is done", async () => {
    const sent = serve(steps(last), [steps({ ...openrouter, revision: 2 })]);
    await open();
    press("Where models run");
    await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    expect(sent[0]?.body).toEqual({ revision: 1, step: 1, answers: {} });
  });

  it("saves what it shows and returns to Home, ready to review", async () => {
    let home = unset;
    const sent = serve(
      steps(last),
      [{ ...steps(last), revision: 2, phase: "saved", saved }],
      () => home,
    );
    await open();
    expect(
      await screen.findByText(
        "Each review sends <b>the</b> selected source to OpenRouter",
      ),
    ).toBeInTheDocument();
    home = ready;
    press("Confirm and save");
    expect(
      await screen.findByText("This repository is set up and ready to review."),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("button", { name: "Review this branch" }),
    ).toBeInTheDocument();
    expect(sent).toEqual([
      { path: "/save", body: { revision: 1, probe: false } },
      { path: "/cancel", body: {} },
    ]);
  });

  it("shows what could not be saved and checks again", async () => {
    const unsaved =
      "The key was not saved in ~/credentials (the disk is full). This trestle ui uses it until it stops. To keep it, run this command:";
    const partly: SetupState = {
      ...steps(last),
      revision: 2,
      phase: "saved",
      saved: {
        ...saved,
        ready: false,
        summary: "2 passed, 1 waiting",
        rows: [
          {
            label: "Key",
            value: unsaved,
            state: "fail",
            next: ["trestle keys set NAME"],
          },
        ],
      },
    };
    const sent = serve(steps(last), [partly]);
    await open();
    press("Confirm and save");
    expect(await screen.findByText(/Reviews cannot run yet/)).toBeVisible();
    const row = screen.getByText(unsaved).closest(".row")!;
    expect(
      within(row as HTMLElement).getByText("trestle keys set NAME"),
    ).toBeInTheDocument();
    press("Check again");
    await waitFor(() => expect(sent[1]?.path).toBe("/reload"));
  });

  it("keeps the step when saving fails, and can try again", async () => {
    const failed = steps({
      ...last,
      revision: 2,
      problem: { text: "saving the setup failed: the disk is full." },
    });
    const sent = serve(steps(last), [failed]);
    await open();
    press("Confirm and save");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Saving the setup failed: the disk is full.",
    );
    press("Confirm and save");
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]?.body.revision).toBe(2);
  });

  it("asks for evidence before it can save, and fetches a page", async () => {
    const url = question(5, "broker-evidence-url", {
      kind: "evidence",
      group: "the terms",
      missing: true,
    });
    const waiting = { ...last, declarations: undefined, questions: [url] };
    const typed = { ...url, value: "https://a.example/terms" };
    const sent = serve(steps(waiting), [
      steps({ ...waiting, revision: 2, questions: [typed] }),
      steps({
        ...waiting,
        revision: 3,
        questions: [
          {
            ...typed,
            missing: false,
            fetched: "4f4f",
            fetched_from: "https://a.example/moved",
            fetched_bytes: 12,
          },
          question(5, "broker-evidence-record", {
            kind: "yesno",
            group: "the terms",
            label: "Record it?",
            value: "no",
          }),
        ],
      }),
    ]);
    await open();
    expect(
      screen.queryByRole("button", { name: "Confirm and save" }),
    ).toBeNull();
    fireEvent.change(screen.getByLabelText("broker-evidence-url"), {
      target: { value: "https://a.example/terms" },
    });
    press("Fetch the page for the terms");
    const record = await screen.findByRole("switch", { name: "Record it?" });
    expect(screen.getByText("https://a.example/moved")).toBeVisible();
    expect(screen.getByText("Redirected to")).toBeVisible();
    expect(screen.getByText("4f4f")).toBeVisible();
    fireEvent.click(record);
    await waitFor(() => expect(sent).toHaveLength(3));
    expect(sent.map((item) => item.body)).toEqual([
      {
        revision: 1,
        step: 5,
        answers: { "broker-evidence-url": "https://a.example/terms" },
      },
      { revision: 2, question: "broker-evidence-url" },
      { revision: 3, step: 5, answers: { "broker-evidence-record": "yes" } },
    ]);
  });

  it("shows the newer setup when another window changed it", async () => {
    const sent = serve(steps(last), [
      {
        error:
          "the setup was changed in another window. This page now shows the latest version; check it and try again",
        status: 409,
      },
    ]);
    await open();
    press("Confirm and save");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The setup was changed in another window",
    );
    expect(sent).toHaveLength(1);
  });
});

describe("a saved setup", () => {
  const choose: SetupState = {
    ...steps(),
    phase: "choose",
    destination: "OpenRouter",
    key: { ...setupKey, set: "saved" },
    changes: [
      { setting: "route", label: "Provider and models", value: "a, b" },
      { setting: "key", label: "API key", value: "saved" },
      {
        setting: "spending",
        label: "Spending limit",
        value: "$20.00 monthly limit",
        question: "USD per month",
        proposed: "20.00",
      },
      {
        setting: "checks",
        label: "Repository checks",
        value: "off",
        question: "Run the tests?",
        proposed: "no",
      },
    ],
  };

  it("replaces the key and changes the limit and the checks in place", async () => {
    const noted = (revision: number, text: string): SetupState => ({
      ...choose,
      revision,
      notice: { text },
    });
    const sent = serve(
      choose,
      [noted(2, "Saved the key."), noted(3, "Saved a limit."), noted(4, "On.")],
      ready,
    );
    await open();
    press("Change: API key");
    const input = screen.getByLabelText("OpenRouter API key");
    fireEvent.input(input, { target: { value: secret } });
    press("Save");
    expect(await screen.findByText("Saved the key.")).toBeInTheDocument();
    expect(document.documentElement.outerHTML).not.toContain(secret);
    expect(
      screen.getByRole("button", { name: "Change: API key" }),
    ).toHaveFocus();
    press("Change: Spending limit");
    const amount = screen.getByLabelText("USD per month");
    const change = screen.getByRole("button", {
      name: "Change: Spending limit",
    });
    fireEvent.change(amount, { target: { value: " " } });
    press("Save");
    expect(change).toHaveFocus();
    press("Change: Spending limit");
    press("Cancel");
    expect(change).toHaveFocus();
    press("Change: Spending limit");
    fireEvent.change(screen.getByLabelText("USD per month"), {
      target: { value: "12" },
    });
    press("Save");
    expect(await screen.findByText("Saved a limit.")).toBeInTheDocument();
    expect(change).toHaveFocus();
    press("Change: Repository checks");
    fireEvent.click(screen.getByRole("switch", { name: "Run the tests?" }));
    press("Save");
    expect(await screen.findByText("On.")).toBeInTheDocument();
    expect(sent).toEqual([
      { path: "/key", body: { revision: 1, key: secret } },
      {
        path: "/change",
        body: { revision: 2, setting: "spending", value: "12" },
      },
      {
        path: "/change",
        body: { revision: 3, setting: "checks", value: "yes" },
      },
    ]);
  });

  it("starts the steps for another provider or other models", async () => {
    const sent = serve(choose, [steps({ ...openrouter, revision: 2 })], ready);
    await open();
    press("Change: Provider and models");
    await screen.findByRole("heading", {
      name: "Where should the two models run?",
    });
    expect(sent[0]?.body).toEqual({ revision: 1, setting: "route", value: "" });
  });

  it("says why there is nothing to set up", async () => {
    serve(
      {
        ...steps(),
        phase: "blocked",
        problem: { text: "this folder is not inside a Git checkout" },
      },
      [],
    );
    await open();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "This folder is not inside a Git checkout",
    );
    press("Close");
    expect(
      await screen.findByRole("button", { name: "Set up this repository" }),
    ).toBeInTheDocument();
  });
});

describe("late answers", () => {
  // controlled answers each request when its turn comes.
  function controlled(home: Home = unset) {
    const waiting: {
      path: string;
      answer: (state: SetupState | null | Error) => void;
    }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
        const path = String(input);
        if (!path.startsWith("/api/setup")) {
          const body = path === "/api/home" ? home : { turns: [], id: "" };
          return {
            ok: true,
            status: 200,
            json: async () => (path.startsWith("/api/doctor") ? [] : body),
          } as Response;
        }
        const setup = await new Promise<SetupState | null | Error>((answer) => {
          waiting.push({ path: `${init.method ?? "GET"} ${path}`, answer });
        });
        const refused = setup instanceof Error;
        return {
          ok: !refused,
          status: refused ? 409 : 200,
          json: async () => (refused ? { error: setup.message } : { setup }),
        } as Response;
      }),
    );
    const answer = async (path: string, state: SetupState | null | Error) => {
      await waitFor(() =>
        expect(waiting.some((item) => item.path === path)).toBe(true),
      );
      const index = waiting.findIndex((item) => item.path === path);
      const [item] = waiting.splice(index, 1);
      await act(async () => item!.answer(state));
    };
    return {
      waiting,
      answer,
      refuse: (path: string) =>
        answer(
          path,
          new Error(
            "this setup was closed, perhaps in another window. Open the setup again to continue",
          ),
        ),
    };
  }

  it("does not bring a canceled setup back", async () => {
    const server = controlled();
    render(<App hasToken />);
    await server.answer("GET /api/setup", steps(openrouter));
    fireEvent.click(screen.getByRole("radio", { name: /This machine/ }));
    await waitFor(() =>
      expect(server.waiting[0]?.path).toBe("POST /api/setup/answers"),
    );
    press("Cancel");
    await server.answer("POST /api/setup/cancel", null);
    await server.answer(
      "POST /api/setup/answers",
      steps({ revision: 2, provider: "local" }),
    );
    expect(
      await screen.findByRole("button", { name: "Set up this repository" }),
    ).toBeInTheDocument();
    // The next setup does not wait for the canceled one's request.
    press("Set up this repository");
    await server.answer("POST /api/setup", steps({ session: "s2" }));
    expect(
      screen.getByRole("heading", { name: "Where should the two models run?" }),
    ).toBeInTheDocument();
  });

  it("sends nothing that was queued for an ended setup to the next one", async () => {
    const server = controlled();
    render(<App hasToken />);
    await server.answer("GET /api/setup", steps(openrouter));
    const key = screen.getByLabelText("OpenRouter API key");
    fireEvent.input(key, { target: { value: secret } });
    fireEvent.click(screen.getByRole("radio", { name: /This machine/ }));
    fireEvent.click(screen.getByRole("radio", { name: /OpenRouter/ }));
    // Another window replaced the setup before the first pick arrived.
    await server.refuse("POST /api/setup/answers");
    await server.answer(
      "GET /api/setup",
      steps({ ...openrouter, session: "s2" }),
    );
    await act(async () => {
      await new Promise((done) => setTimeout(done, 20));
    });
    expect(server.waiting).toEqual([]);
    expect(screen.getByLabelText("OpenRouter API key")).toHaveValue("");
  });

  it("drops a read that was under way when the setup was canceled", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = controlled();
    render(<App hasToken />);
    await server.answer("GET /api/setup", steps({ busy: true }));
    press("Cancel");
    await act(() => vi.advanceTimersByTimeAsync(1100));
    await waitFor(() => expect(server.waiting).toHaveLength(2));
    await server.answer("POST /api/setup/cancel", null);
    await server.answer("GET /api/setup", steps({ busy: true }));
    expect(
      await screen.findByRole("button", { name: "Set up this repository" }),
    ).toBeInTheDocument();
  });

  it("cancels once, however often Cancel is pressed", async () => {
    const server = controlled();
    render(<App hasToken />);
    await server.answer("GET /api/setup", steps(openrouter));
    press("Cancel");
    press("Cancel");
    await waitFor(() => expect(server.waiting).toHaveLength(2));
    await server.answer("POST /api/setup/cancel", null);
    await server.refuse("POST /api/setup/cancel");
    await server.answer("GET /api/setup", null);
    expect(
      await screen.findByRole("button", { name: "Set up this repository" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("keeps a setup that was opened before the first read ended", async () => {
    const server = controlled(ready);
    render(<App hasToken />);
    fireEvent.click(
      await screen.findByRole("button", { name: "Change setup" }),
    );
    await server.answer("POST /api/setup", steps(openrouter));
    await server.answer("GET /api/setup", null);
    expect(
      screen.getByRole("heading", { name: "Where should the two models run?" }),
    ).toBeInTheDocument();
  });

  it("polls one at a time, and shows no older revision", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = controlled();
    render(<App hasToken />);
    await server.answer("GET /api/setup", steps({ revision: 4, busy: true }));
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(server.waiting).toHaveLength(1);
    await server.answer(
      "GET /api/setup",
      steps({ revision: 3, step: 2, questions: pair() }),
    );
    expect(
      screen.getByRole("heading", { name: "Where should the two models run?" }),
    ).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(1100));
    await server.answer(
      "GET /api/setup",
      steps({ revision: 5, step: 2, questions: pair() }),
    );
    expect(
      screen.getByRole("heading", { name: "Which two models should review?" }),
    ).toBeInTheDocument();
  });

  it("words an empty answer, and offers to try again", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async (input: RequestInfo | URL) =>
          ({
            ok: true,
            status: 200,
            json: async () => {
              if (String(input).startsWith("/api/setup")) {
                throw new SyntaxError("no body");
              }
              if (String(input).startsWith("/api/doctor")) {
                return [];
              }
              return String(input) === "/api/home"
                ? unset
                : { turns: [], id: "" };
            },
          }) as Response,
      ),
    );
    render(<App hasToken />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Trestle ui sent an empty answer",
    );
    expect(screen.getByRole("button", { name: "Try again" })).toBeVisible();
  });
});

describe("the ChatGPT plan", () => {
  const usage = "https://chatgpt.com/settings/usage";
  const address = `http://127.0.0.1:41000/sign-in/${"ab".repeat(16)}`;
  const plan: Partial<SetupState> = {
    provider: "chatgpt-plan",
    destination:
      "Each review scans the selected source for secrets, then sends it to OpenAI under the ChatGPT account you sign in with.",
    providers: [
      ...steps().providers!,
      {
        key: "chatgpt-plan",
        name: "ChatGPT plan",
        about: "The models of your ChatGPT plan at OpenAI.",
        detail: "Plan usage · ChatGPT sign-in",
      },
    ],
    questions: [
      question(1, "chatgpt", {
        missing: true,
        problem: "Sign in with ChatGPT to continue.",
      }),
    ],
    chatgpt: { status: "signed-out", usage },
  };
  const signedIn = (revision: number, rest: Partial<SetupChatGPT> = {}) =>
    steps({
      ...plan,
      revision,
      questions: [],
      chatgpt: { status: "signed-in", account: "0a1b2c3d", usage, ...rest },
    });

  it("offers the plan's card, signs in with Continue with ChatGPT and asks until the sign-in ends", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const pending = (revision: number) =>
      steps({
        ...plan,
        revision,
        chatgpt: { status: "pending", open: address, usage },
      });
    const sent = serve(steps(plan), [pending(2), pending(3), signedIn(4)]);
    await open();
    const card = await screen.findByRole("radio", { name: /ChatGPT plan/ });
    expect(card).toBeChecked();
    expect(screen.getByText("Using ChatGPT plan")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Manage usage" })).toHaveAttribute(
      "href",
      usage,
    );
    expect(screen.queryByText("Sign in with ChatGPT to continue.")).toBeNull();
    press("Continue with ChatGPT");
    expect(await screen.findByText(address)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Cancel sign-in" }),
    ).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(1600));
    await act(() => vi.advanceTimersByTimeAsync(1600));
    expect(
      await screen.findByText("Signed in to ChatGPT as account 0a1b2c3d."),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Continue with ChatGPT" }),
    ).toBeNull();
    expect(sent).toEqual([
      { path: "/chatgpt/start", body: { revision: 1, value: "" } },
      { path: "/chatgpt/status", body: { revision: 2 } },
      { path: "/chatgpt/status", body: { revision: 3 } },
    ]);
  });

  it("cancels a sign-in under way, and shows only the addresses it expects", async () => {
    const sent = serve(
      steps({
        ...plan,
        chatgpt: {
          status: "pending",
          open: "https://example.com/sign-in?state=abc",
          usage: "https://example.com/usage",
        },
      }),
      [
        steps({
          ...plan,
          revision: 2,
          chatgpt: {
            status: "canceled",
            message: "the sign-in was stopped",
            usage,
          },
        }),
      ],
    );
    await open();
    expect(document.body.textContent).not.toContain("example.com");
    fireEvent.click(
      await screen.findByRole("button", { name: "Cancel sign-in" }),
    );
    expect(
      await screen.findByText("The sign-in was stopped"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Continue with ChatGPT" }),
    ).toBeVisible();
    expect(sent).toEqual([{ path: "/chatgpt/cancel", body: { revision: 1 } }]);
  });

  it("needs a sign-in to go on, and says why the last one failed", async () => {
    const failed = (revision: number) =>
      steps({
        ...plan,
        revision,
        chatgpt: {
          status: "timed-out",
          message: "ChatGPT sign-in failed: no callback within 10m0s",
          usage,
        },
      });
    const sent = serve(failed(1), [failed(2)]);
    await open();
    expect(
      await screen.findByText(
        "ChatGPT sign-in failed: no callback within 10m0s",
      ),
    ).toBeInTheDocument();
    press("Continue to models");
    const button = screen.getByRole("button", {
      name: "Continue with ChatGPT",
    });
    await waitFor(() =>
      expect(button).toHaveAccessibleDescription(
        "Sign in with ChatGPT to continue.",
      ),
    );
    expect(sent.map((item) => item.path)).toEqual(["/answers"]);
  });

  it("names accounts by their tag, uses another one and signs out", async () => {
    const sent = serve(
      signedIn(1, {
        accounts: [{ tag: "ffee0011", ready: true }, { tag: "99887766" }],
      }),
      [
        signedIn(2, {
          account: "ffee0011",
          accounts: [{ tag: "0a1b2c3d", ready: true }, { tag: "99887766" }],
        }),
        steps({
          ...plan,
          revision: 3,
          chatgpt: {
            status: "signed-out",
            message:
              "Signed out of ChatGPT as account ffee0011: OpenAI confirmed that the sign-in is revoked, and its tokens are deleted on this machine.",
            accounts: [
              { tag: "0a1b2c3d", ready: true },
              { tag: "99887766" },
              { tag: "ffee0011" },
            ],
            usage,
          },
        }),
      ],
    );
    await open();
    expect(
      await screen.findByText("Signed in to ChatGPT as account 0a1b2c3d."),
    ).toBeInTheDocument();
    const others = screen.getByRole("list", { name: "Other ChatGPT accounts" });
    expect(
      within(others).getByRole("button", { name: "Sign in again" }),
    ).toBeInTheDocument();
    fireEvent.click(within(others).getByRole("button", { name: "Use" }));
    expect(
      await screen.findByText("Signed in to ChatGPT as account ffee0011."),
    ).toBeInTheDocument();
    press("Sign out");
    expect(
      await screen.findByText(/^Signed out of ChatGPT as account ffee0011:/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Continue with ChatGPT" }),
    ).toBeVisible();
    expect(sent).toEqual([
      { path: "/chatgpt/use", body: { revision: 1, value: "ffee0011" } },
      { path: "/chatgpt/sign-out", body: { revision: 2 } },
    ]);
  });

  it("picks the models of the plan and shows its consent facts and usage", async () => {
    const planModels = [
      { id: "gpt-finder", notes: ["Finder"] },
      { id: "gpt-checker", notes: ["Checker"] },
    ];
    const listed: Partial<SetupState> = {
      ...plan,
      step: 2,
      finder: planModels,
      same_models: true,
      chatgpt: { status: "signed-in", account: "0a1b2c3d", usage },
    };
    const sent = serve(steps({ ...listed, questions: pair() }), [
      steps({ ...listed, revision: 2, questions: pair("gpt-finder") }),
      steps({
        ...listed,
        revision: 3,
        step: 5,
        questions: [],
        summary: [
          {
            label: "Usage",
            value: `Using ChatGPT plan · Manage usage: ${usage}`,
            state: "ok",
          },
        ],
        declarations: [
          {
            title: "sending your source to OpenAI under your ChatGPT plan",
            facts: [
              `its use counts against that account's ChatGPT plan, not an API key (Manage usage: ${usage})`,
            ],
            doc: "docs/remote-model-review.md#chatgpt-plan",
          },
        ],
      }),
    ]);
    await open();
    const finder = await screen.findByRole("region", { name: "Finder" });
    fireEvent.click(within(finder).getByRole("radio", { name: /gpt-finder/ }));
    await within(finder).findByText("gpt-finder", { selector: "code" });
    const checker = screen.getByRole("region", { name: "Checker" });
    fireEvent.click(
      within(checker).getByRole("radio", { name: /gpt-checker/ }),
    );
    expect(
      await screen.findByText(
        "Sending your source to OpenAI under your ChatGPT plan",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(`Using ChatGPT plan · Manage usage: ${usage}`),
    ).toBeInTheDocument();
    expect(sent.map((item) => item.body.answers)).toEqual([
      { "generation-model": "gpt-finder" },
      { "verification-model": "gpt-checker" },
    ]);
  });

  it("says a saved setup uses the plan, and signs its account in again", async () => {
    const choose: SetupState = {
      ...steps(),
      phase: "choose",
      destination: "ChatGPT plan (https://api.openai.com/v1)",
      changes: [
        { setting: "route", label: "Provider and models", value: "a, b" },
      ],
      chatgpt: { status: "signed-out", account: "0a1b2c3d", usage },
    };
    const sent = serve(
      choose,
      [
        {
          ...choose,
          revision: 2,
          chatgpt: { status: "pending", open: address, usage },
        },
      ],
      ready,
    );
    await open();
    expect(
      await screen.findByText(
        "Account 0a1b2c3d needs a new sign-in to use the plan.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Using ChatGPT plan")).toBeInTheDocument();
    press("Continue with ChatGPT");
    expect(await screen.findByText(address)).toBeInTheDocument();
    expect(sent[0]).toEqual({
      path: "/chatgpt/start",
      body: { revision: 1, value: "" },
    });
  });
});
