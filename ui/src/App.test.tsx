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
import type {
  DiscussionTurn,
  EventsPage,
  Finding,
  Home,
  KeySpending,
  Review,
  Turn,
} from "./types";

const token = "ab".repeat(32);
const head = "1".repeat(40);
const base = "2".repeat(40);

function review(overrides: Partial<Review> = {}): Review {
  return {
    status: "findings",
    ci: "blocked",
    finished: true,
    base,
    head,
    reviewers: ["general", "bug_hunter"],
    findings: [
      {
        rank: 1,
        identity: "f1",
        severity: "high",
        title: "Rounding <script>alert(1)</script> truncates",
        claim: "RoundHalfEven truncates toward zero.",
        category: "correctness",
        fix: "Use math.RoundToEven(x).",
        path: "ledger/round.go",
        side: "head",
        start_line: 5,
        end_line: 6,
        blocking: true,
        reviewers: ["general", "bug_hunter"],
      },
    ],
    cost_micro_usd: 410000,
    cost_known: true,
    ...overrides,
  };
}

function home(): Home {
  return {
    title: "~/src/ledger",
    ready: true,
    checks: "allowed",
    change: "fix/rounding → main · 3 commits · 4 files changed",
    rows: [
      { label: "Repository", value: "~/src/ledger", state: "ok" },
      {
        label: "Runs on",
        value: "OpenRouter, zero data retention",
        state: "ok",
      },
      { label: "Finder", value: "deepseek-v4-flash", state: "ok" },
      {
        label: "Update",
        value: "0.1.1 is available",
        state: "attention",
        next: ["yu update"],
      },
    ],
    history: [
      { id: "r1", recorded_at: new Date().toISOString(), review: review() },
      {
        id: "r2",
        recorded_at: "2026-01-05T10:00:00Z",
        review: review({
          status: "no_candidates",
          ci: "pass",
          findings: [],
          cost_micro_usd: 190000,
        }),
      },
    ],
  };
}

type Handler = (url: string, init: RequestInit) => unknown;

interface Reply {
  status: number;
  body: unknown;
}

const sourceLines = Array.from(
  { length: 12 },
  (_, index) => `line ${index + 1}`,
);

// mockServer answers the API from routes; a route returns a body, a Reply
// or a promise of either.
function mockServer(routes: Record<string, Handler>) {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = String(input);
      const key = `${init.method ?? "GET"} ${url.split("?")[0]}`;
      const route = routes[key];
      const answer = route
        ? await route(url, init)
        : { status: 404, body: { error: "no such request" } };
      const reply: Reply =
        answer !== null &&
        typeof answer === "object" &&
        "status" in answer &&
        "body" in answer
          ? (answer as Reply)
          : { status: 200, body: answer };
      return {
        ok: reply.status >= 200 && reply.status < 300,
        status: reply.status,
        json: async () => reply.body,
        text: async () => String(reply.body),
      } as Response;
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function defaults(): Record<string, Handler> {
  return {
    "GET /api/home": () => home(),
    "GET /api/reviews/current": () => ({ id: "" }),
    "GET /api/source": () => ({ lines: sourceLines }),
    "GET /api/doctor": () => [],
    "GET /api/discussions": () => ({ turns: [] }),
    "GET /api/learnings": () => ({ learnings: [] }),
  };
}

beforeEach(() => {
  window.history.replaceState(null, "", `/#token=${token}`);
  takeToken();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// sentTokens are the tokens of the requests made.
function sentTokens(fetchMock: ReturnType<typeof mockServer>): string[] {
  return fetchMock.mock.calls.map(([url, init]) => {
    expect(String(url)).not.toContain(token);
    const headers = (init as RequestInit).headers as Record<string, string>;
    return headers.Authorization ?? "";
  });
}

describe("token", () => {
  it("is removed from the address, sent as a header and kept only for the tab", async () => {
    window.sessionStorage.clear();
    window.history.replaceState(null, "", `/#token=${token}`);
    expect(takeToken()).toBe(true);
    expect(window.location.hash).toBe("");
    expect(window.location.pathname).toBe("/");
    expect(window.location.href).not.toContain(token);

    const fetchMock = mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");

    expect(fetchMock).toHaveBeenCalled();
    expect(new Set(sentTokens(fetchMock))).toEqual(
      new Set([`Bearer ${token}`]),
    );
    expect(Object.values({ ...window.sessionStorage })).toEqual([token]);
    expect({ ...window.localStorage }).toEqual({});
    expect(document.cookie).toBe("");
  });

  it("keeps working after a reload of the tab", async () => {
    // A reload loads the page again without the token in the address.
    window.history.replaceState(null, "", "/");
    expect(takeToken()).toBe(true);
    expect(window.location.href).not.toContain(token);
    const fetchMock = mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    expect(new Set(sentTokens(fetchMock))).toEqual(
      new Set([`Bearer ${token}`]),
    );
  });

  it("works for the page without storage, until a reload", async () => {
    // A browser that blocks the storage throws when the page reaches for it.
    vi.spyOn(window, "sessionStorage", "get").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });
    window.history.replaceState(null, "", `/#token=${token}`);
    expect(takeToken()).toBe(true);
    const fetchMock = mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    expect(new Set(sentTokens(fetchMock))).toEqual(
      new Set([`Bearer ${token}`]),
    );
    window.history.replaceState(null, "", "/");
    expect(takeToken()).toBe(false);
  });

  it("forgets a token that the server refuses", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({ status: 401, body: { error: "no" } }),
    });
    render(<App hasToken />);
    await screen.findByText("Open the address that yu ui printed.");
    window.history.replaceState(null, "", "/");
    expect(takeToken()).toBe(false);
  });

  it("asks for the printed address without a token", () => {
    window.sessionStorage.clear();
    window.history.replaceState(null, "", "/");
    expect(takeToken()).toBe(false);
    const fetchMock = mockServer(defaults());
    render(<App hasToken={false} />);
    expect(
      screen.getByText("Open the address that yu ui printed."),
    ).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("rejects a malformed token, clears the address and keeps no token", () => {
    window.history.replaceState(null, "", "/#token=xyz");
    expect(takeToken()).toBe(false);
    expect(window.location.hash).toBe("");
    expect(takeToken()).toBe(false);
  });

  it("shows the address page when the server refuses the token", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({ status: 401, body: { error: "no" } }),
    });
    render(<App hasToken />);
    expect(
      await screen.findByText("Open the address that yu ui printed."),
    ).toBeInTheDocument();
  });
});

describe("home", () => {
  it("renders the branch, the setup rows and the history", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    expect(await screen.findByText("fix/rounding → main")).toBeInTheDocument();
    expect(screen.getByText("3 commits · 4 files changed")).toBeInTheDocument();
    expect(
      screen.getByText("OpenRouter, zero data retention"),
    ).toBeInTheDocument();
    expect(screen.getByText("yu update")).toBeInTheDocument();
    expect(screen.getByText("~/src/ledger")).toBeInTheDocument();
    const history = screen.getByRole("region", { name: "Recent reviews" });
    expect(within(history).getByText("Blocked")).toBeInTheDocument();
    expect(
      within(history).getByText("1 confirmed problem"),
    ).toBeInTheDocument();
    expect(within(history).getByText("Nothing confirmed")).toBeInTheDocument();
    expect(within(history).getByText("$0.41")).toBeInTheDocument();
    expect(within(history).getByText("$0.19")).toBeInTheDocument();
    expect(
      await screen.findByText("Doctor found no problems."),
    ).toBeInTheDocument();
  });

  it("skips to the content without changing the address", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    const address = window.location.href;
    const link = screen.getByRole("link", { name: "Skip to content" });
    link.focus();
    expect(fireEvent.click(link)).toBe(false);
    expect(screen.getByRole("main")).toHaveFocus();
    expect(window.location.href).toBe(address);
  });

  it("reads the last doctor result, and runs the checks on the doctor screen", async () => {
    const fetchMock = mockServer(defaults());
    const doctorCalls = () =>
      fetchMock.mock.calls
        .map(([url]) => String(url))
        .filter((url) => url.startsWith("/api/doctor"));
    render(<App hasToken />);
    await screen.findByText("Doctor found no problems.");
    expect(doctorCalls()).toEqual(["/api/doctor?last"]);
    fireEvent.click(screen.getByRole("button", { name: "Doctor" }));
    await screen.findByText("No problems");
    expect(doctorCalls()).toEqual(["/api/doctor?last", "/api/doctor"]);
  });

  it("teaches the first review when there is no history", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({ ...home(), history: [] }),
    });
    render(<App hasToken />);
    expect(
      await screen.findByText(/Your first review takes a few minutes/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Review this branch" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Recent reviews")).toBeNull();
  });
});

describe("spending", () => {
  const key = (rest: Partial<KeySpending> = {}): KeySpending => ({
    label: "DA_YU_PROVIDER_OPENROUTER (openrouter)",
    period: "month",
    spent: "$3.94",
    limit: "$20.00",
    percent: 19,
    alerts: "80% and 100%",
    state: "ok",
    next: "yu usage set --limit USD",
    ...rest,
  });
  const card = async (spending: KeySpending[]) => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({ ...home(), spending }),
    });
    render(<App hasToken />);
    return within(await screen.findByRole("region", { name: /^Spending/ }));
  };

  it("shows a key with a labelled meter and the command", async () => {
    const shown = await card([key()]);
    expect(shown.getByText("Spending this month")).toBeInTheDocument();
    expect(shown.getByText("of $20.00")).toBeInTheDocument();
    expect(shown.getByText("19% used")).toBeInTheDocument();
    expect(shown.getByText("Alerts at 80% and 100%")).toBeInTheDocument();
    const meter = shown.getByRole("meter", {
      name: "Spending of DA_YU_PROVIDER_OPENROUTER (openrouter)",
    });
    expect(meter).toHaveAttribute("aria-valuenow", "19");
    expect(meter).toHaveAttribute("aria-valuetext", "$3.94 of $20.00, 19%");
    expect(shown.getByText("yu usage set --limit USD")).toBeInTheDocument();
  });

  it("says in words that a key is near, at or over its limit", async () => {
    const shown = await card([
      key({ label: "a", percent: 85, state: "attention" }),
      key({ label: "b", percent: 100, state: "fail" }),
      key({ label: "c", percent: 102, state: "fail", period: "week" }),
    ]);
    expect(shown.getByText("Spending")).toBeInTheDocument();
    expect(
      shown.getByText("85% used, above an alert level"),
    ).toBeInTheDocument();
    expect(shown.getByText(/^100% used, at the limit/)).toBeInTheDocument();
    expect(
      shown.getByText(
        "102% used, over the limit. No review starts until you raise it or the week ends.",
      ),
    ).toBeInTheDocument();
    expect(shown.getByText("of $20.00 this week")).toBeInTheDocument();
    expect(
      shown
        .getAllByRole("meter")
        .map((meter) => meter.getAttribute("aria-valuenow")),
    ).toEqual(["85", "100", "100"]);
  });

  it("shows a key without a limit, and spending it cannot read", async () => {
    const shown = await card([
      key({ label: "a", limit: undefined, alerts: undefined, unreported: 2 }),
      key({ label: "b", problem: "the ledger is broken", state: "fail" }),
    ]);
    expect(shown.getByText("No limit set")).toBeInTheDocument();
    expect(
      shown.getByText(
        "2 reviews are counted at the most they could have cost, because the provider did not report their usage.",
      ),
    ).toBeInTheDocument();
    expect(shown.getByText("The ledger is broken")).toBeInTheDocument();
    expect(shown.queryByRole("meter")).toBeNull();
  });

  it("shows nothing for a setup without a key that costs money", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        rows: [
          {
            label: "Spending",
            value: "not tracked: these models cost nothing per request",
            state: "ok",
          },
        ],
      }),
    });
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    expect(screen.queryByText(/Spending|not tracked/)).toBeNull();
  });
});

describe("search", () => {
  const press = (key: string, rest = {}, target: Element = document.body) =>
    fireEvent.keyDown(target, { key, ...rest });
  const input = () => screen.queryByRole("combobox");

  it("opens with Ctrl-K, with / outside a field and from the sidebar", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    const button = screen.getByRole("button", { name: /^Search reviews/ });
    button.focus();
    for (const show of [
      () => press("k", { ctrlKey: true }),
      () => press("/"),
      () => fireEvent.click(button),
    ]) {
      show();
      expect(input()).toHaveFocus();
      press("k", { ctrlKey: true }, input()!);
      expect(input()).toBeNull();
      expect(button).toHaveFocus();
    }
    press("k");
    press("k", { metaKey: true });
    press("/", { ctrlKey: true });
    expect(input()).toBeNull();
  });

  it("uses Cmd-K on a Mac", async () => {
    vi.spyOn(navigator, "platform", "get").mockReturnValue("MacIntel");
    mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Cmd K");
    press("k", { ctrlKey: true });
    expect(input()).toBeNull();
    press("k", { metaKey: true });
    expect(input()).toHaveFocus();
  });

  it("leaves / to a text field", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    await openStart();
    const note = screen.getByRole("textbox");
    press("/", {}, note);
    expect(input()).toBeNull();
    press("/", {}, screen.getByRole("switch", { name: "Repository checks" }));
    expect(input()).toHaveFocus();
  });

  it("opens the finding that was chosen", async () => {
    const two = review({
      findings: ["f1", "f2"].map((identity, index) => ({
        ...review().findings[0]!,
        rank: index + 1,
        identity,
        title: `Problem ${identity}`,
      })),
    });
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          ...home().history,
          { id: "r3", recorded_at: "2026-01-02T10:00:00Z", review: two },
        ],
      }),
    });
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    press("/");
    fireEvent.change(input()!, { target: { value: "problem f2" } });
    press("Enter", {}, input()!);
    expect(
      await screen.findByRole("heading", { name: "Problem f2" }),
    ).toBeInTheDocument();
    expect(input()).toBeNull();
    await waitFor(() =>
      expect(document.activeElement).toHaveTextContent("Problem f2"),
    );
  });

  it("runs a command", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");
    press("/");
    fireEvent.change(input()!, { target: { value: "doc" } });
    press("Enter", {}, input()!);
    expect(await screen.findByText("No problems")).toBeInTheDocument();
  });

  it("does not open on the page of the first setup", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({ ...home(), ready: false, history: [] }),
    });
    render(<App hasToken />);
    await screen.findByText("Setup needed");
    press("/");
    press("k", { ctrlKey: true });
    expect(input()).toBeNull();
  });
});

async function openStart() {
  fireEvent.click(
    await screen.findByRole("button", { name: "Review this branch" }),
  );
  return screen.findByRole("button", { name: "Start the review" });
}

function bodyOf(
  fetchMock: ReturnType<typeof mockServer>,
  key: string,
): unknown {
  const call = fetchMock.mock.calls.find(
    ([url, init]) =>
      `${(init as RequestInit).method ?? "GET"} ${String(url)}` === key,
  );
  return call ? JSON.parse(String((call[1] as RequestInit).body)) : undefined;
}

const neverEnding = () => new Promise<never>(() => undefined);

describe("starting a review", () => {
  it("sends the checks, the model-written checks and the note", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": neverEnding,
    });
    render(<App hasToken />);
    const startButton = await openStart();
    expect(
      screen.getByText("OpenRouter, zero data retention"),
    ).toBeInTheDocument();
    const checks = screen.getByRole("switch", { name: "Repository checks" });
    expect(checks).toBeChecked();
    fireEvent.click(
      screen.getByRole("switch", { name: "Model-written checks" }),
    );
    fireEvent.change(
      screen.getByRole("textbox", {
        name: /Anything the reviewers should know/,
      }),
      {
        target: { value: "Negative amounts are refunds." },
      },
    );
    fireEvent.click(startButton);
    await screen.findByText(/^Reviewing/);
    expect(bodyOf(fetchMock, "POST /api/reviews")).toEqual({
      checks: "run",
      model_checks: true,
      note: "Negative amounts are refunds.",
    });
    expect(
      screen.getByText("Negative amounts are refunds."),
    ).toBeInTheDocument();
  });

  it("leaves out an empty note and model-written checks without repository checks", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": neverEnding,
    });
    render(<App hasToken />);
    const startButton = await openStart();
    fireEvent.click(
      screen.getByRole("switch", { name: "Model-written checks" }),
    );
    fireEvent.click(screen.getByRole("switch", { name: "Repository checks" }));
    expect(
      screen.getByRole("switch", { name: "Model-written checks" }),
    ).toBeDisabled();
    fireEvent.click(startButton);
    await screen.findByText(/^Reviewing/);
    expect(bodyOf(fetchMock, "POST /api/reviews")).toEqual({
      checks: "skip",
      model_checks: false,
    });
  });

  it("offers each kind of review, automatic first, and sends the chosen one", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        review_choice: {
          auto: "branch",
          summary: "the commits on fix/rounding since its merge base with main",
          reason:
            "Chosen because HEAD has commits since its merge base with main.",
          kinds: [
            {
              kind: "branch",
              available: true,
              summary:
                "the commits on fix/rounding since its merge base with main",
            },
            {
              kind: "last_commit",
              available: false,
              reason: "HEAD (1111111) is the first commit in this repository.",
            },
            { kind: "commits", available: true },
          ],
        },
      }),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": neverEnding,
    });
    render(<App hasToken />);
    const startButton = await openStart();
    const group = screen.getByRole("group", { name: "What to review" });
    const radios = within(group).getAllByRole("radio");
    expect(radios.map((radio) => radio.closest("label")?.textContent)).toEqual([
      expect.stringMatching(/^Automatic/),
      expect.stringMatching(/^This branch/),
      expect.stringMatching(/^Last commit/),
      expect.stringMatching(/^Two commits/),
    ]);
    expect(radios[0]).toBeChecked();
    expect(
      within(group).getByText(
        "Chosen because HEAD has commits since its merge base with main.",
      ),
    ).toBeInTheDocument();
    expect(radios[2]).toBeDisabled();
    expect(radios[2]).toHaveAccessibleDescription(
      "HEAD (1111111) is the first commit in this repository.",
    );

    fireEvent.click(radios[3]!);
    expect(startButton).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox", { name: "Base" }), {
      target: { value: " main " },
    });
    expect(screen.getByRole("textbox", { name: "Head" })).toHaveAttribute(
      "placeholder",
      "HEAD",
    );
    fireEvent.click(startButton);
    await screen.findByText(/^Reviewing/);
    expect(bodyOf(fetchMock, "POST /api/reviews")).toEqual({
      kind: "commits",
      base: "main",
      checks: "run",
      model_checks: false,
    });
  });

  it("sends the branch kind when it is chosen", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        review_choice: {
          auto: "last_commit",
          summary: "the last commit, HEAD against its first parent",
          kinds: [
            { kind: "branch", available: true, summary: "the commits on main" },
            { kind: "last_commit", available: true },
            { kind: "commits", available: true },
          ],
        },
      }),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": neverEnding,
    });
    render(<App hasToken />);
    const startButton = await openStart();
    fireEvent.click(screen.getByRole("radio", { name: /^This branch/ }));
    fireEvent.click(startButton);
    await screen.findByText(/^Reviewing/);
    expect(bodyOf(fetchMock, "POST /api/reviews")).toEqual({
      kind: "branch",
      checks: "run",
      model_checks: false,
    });
  });

  it("offers the review since my last review and sends that kind", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        review_choice: {
          auto: "since_last",
          summary:
            "the 2 commits since your review of 3f2a9c1b0d4e (open findings carried: 3)",
          kinds: [
            {
              kind: "since_last",
              available: true,
              summary:
                "the 2 commits since your review of 3f2a9c1b0d4e (open findings carried: 3)",
            },
            { kind: "branch", available: true },
            { kind: "last_commit", available: true },
            { kind: "commits", available: true },
          ],
        },
      }),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": neverEnding,
    });
    render(<App hasToken />);
    const startButton = await openStart();
    fireEvent.click(
      screen.getByRole("radio", { name: /^Since my last review/ }),
    );
    fireEvent.click(startButton);
    await screen.findByText(/^Reviewing/);
    expect(bodyOf(fetchMock, "POST /api/reviews")).toEqual({
      kind: "since_last",
      checks: "run",
      model_checks: false,
    });
  });

  it("offers the uncommitted changes when there are some and sends that kind", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        review_choice: {
          auto: "branch",
          summary: "the commits on fix/rounding since its merge base with main",
          kinds: [
            { kind: "branch", available: true },
            { kind: "last_commit", available: true },
            {
              kind: "uncommitted",
              available: true,
              summary:
                "your staged, unstaged and untracked changes against HEAD",
            },
            { kind: "commits", available: true },
          ],
        },
      }),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": neverEnding,
    });
    render(<App hasToken />);
    const startButton = await openStart();
    const group = screen.getByRole("group", { name: "What to review" });
    const radios = within(group).getAllByRole("radio");
    expect(radios.map((radio) => radio.closest("label")?.textContent)).toEqual([
      expect.stringMatching(/^Automatic/),
      expect.stringMatching(/^This branch/),
      expect.stringMatching(/^Last commit/),
      expect.stringMatching(/^My uncommitted changes/),
      expect.stringMatching(/^Two commits/),
    ]);
    expect(radios[3]).toHaveAccessibleDescription(
      "Your staged, unstaged and untracked changes against HEAD",
    );
    expect(
      screen.queryByText(/^Only committed changes are reviewed/),
    ).not.toBeInTheDocument();
    fireEvent.click(radios[3]!);
    fireEvent.click(startButton);
    await screen.findByText(/^Reviewing/);
    expect(bodyOf(fetchMock, "POST /api/reviews")).toEqual({
      kind: "uncommitted",
      checks: "run",
      model_checks: false,
    });
  });

  it("offers to watch the review that is already running", async () => {
    mockServer({
      ...defaults(),
      "POST /api/reviews": () => ({
        status: 409,
        body: { error: "a review is already running" },
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await openStart());
    expect(
      await screen.findByText("a review is already running"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Watch the running review" }),
    ).toBeInTheDocument();
  });
});

describe("the events loop", () => {
  it("renders stages and reviewers, then shows the findings when done", async () => {
    let finish: (page: EventsPage) => void = () => undefined;
    const froms: string[] = [];
    mockServer({
      ...defaults(),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": (url) => {
        const from =
          new URL(url, "http://127.0.0.1").searchParams.get("from") ?? "";
        froms.push(from);
        if (from === "0") {
          const at = new Date().toISOString();
          return {
            events: [
              { kind: "stage", at, stage: "Repository checks" },
              {
                kind: "stage_done",
                at,
                stage: "Repository checks",
                seconds: 42,
              },
              { kind: "stage", at, stage: "Finding problems" },
              { kind: "reviewers", at, total: 2 },
              { kind: "reviewer_started", at, reviewer: "general" },
              { kind: "request", at, reviewer: "general", request: "finder" },
              { kind: "notice", at, text: "Spending is at 80% of the limit." },
            ],
            next: 7,
            done: false,
          };
        }
        return new Promise<EventsPage>((resolve) => {
          finish = resolve;
        });
      },
    });
    render(<App hasToken />);
    fireEvent.click(await openStart());

    expect(await screen.findByText("42s")).toBeInTheDocument();
    expect(
      screen
        .getByText("Repository checks", { selector: ".step-name" })
        .closest("li"),
    ).toHaveClass("is-done");
    expect(
      screen
        .getByText("Finding problems", { selector: ".step-name" })
        .closest("li"),
    ).toHaveAttribute("aria-current", "step");
    // The whole pipeline shows from the start, the steps to come muted.
    expect(
      screen
        .getByText("Checking findings", { selector: ".step-name" })
        .closest("li"),
    ).toHaveClass("is-pending");
    expect(
      screen.getByText("Indexing", { selector: ".step-name" }).closest("li"),
    ).toHaveClass("is-skipped");
    // The time is never less than the finished steps.
    expect(screen.getByText(/^Running for 42s/)).toBeInTheDocument();
    expect(
      screen.getByRole("progressbar", { name: "Steps done" }),
    ).toHaveAttribute("aria-valuenow", "3");
    expect(screen.getByText("0 of 2 done")).toBeInTheDocument();
    expect(screen.getByText("Reviewer 2")).toBeInTheDocument();
    expect(
      screen.getByText("Spending is at 80% of the limit."),
    ).toBeInTheDocument();
    await waitFor(() => expect(froms).toContain("7"));

    await act(async () => {
      finish({
        events: [],
        next: 7,
        done: true,
        result: { code: 1, record_id: "r9", review: review() },
      });
    });
    expect(
      await screen.findByRole("heading", {
        name: "Rounding <script>alert(1)</script> truncates",
      }),
    ).toBeInTheDocument();
  });

  it("shows the problem and the hint of a review that did not run", async () => {
    mockServer({
      ...defaults(),
      "POST /api/reviews": () => ({
        status: 201,
        body: { id: "0123456789abcdef" },
      }),
      "GET /api/reviews/0123456789abcdef/events": () => ({
        events: [],
        next: 0,
        done: true,
        result: {
          code: 2,
          problem: "This repository has no setup.",
          hint: "yu init\nyu doctor",
        },
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await openStart());
    expect(
      await screen.findByText("The review did not run"),
    ).toBeInTheDocument();
    expect(
      screen.getByText("This repository has no setup."),
    ).toBeInTheDocument();
    expect(screen.getByText("yu init")).toBeInTheDocument();
    expect(screen.getByText("yu doctor")).toBeInTheDocument();
  });

  it("reattaches to a running review on load", async () => {
    mockServer({
      ...defaults(),
      "GET /api/reviews/current": () => ({ id: "fedcba9876543210" }),
      "GET /api/reviews/fedcba9876543210/events": neverEnding,
    });
    render(<App hasToken />);
    fireEvent.click(
      await screen.findByRole("button", { name: "Watch the review" }),
    );
    expect(await screen.findByText(/^Reviewing/)).toBeInTheDocument();
  });
});

describe("findings", () => {
  it("opens the newest review once the history is here", async () => {
    let arrive: (value: Home) => void = () => undefined;
    mockServer({
      ...defaults(),
      "GET /api/home": () =>
        new Promise<Home>((resolve) => {
          arrive = resolve;
        }),
    });
    render(<App hasToken />);
    fireEvent.click(screen.getByRole("button", { name: "Reviews" }));
    expect(screen.getByText("Loading the reviews")).toBeInTheDocument();
    expect(screen.queryByText("No review yet")).toBeNull();
    await act(async () => arrive(home()));
    expect(
      await screen.findByRole("heading", { name: /^Rounding/ }),
    ).toBeInTheDocument();
  });

  it("shows the code with the finding's lines highlighted and model text as plain text", async () => {
    const fetchMock = mockServer(defaults());
    const { container } = render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));

    const title = await screen.findByRole("heading", {
      name: "Rounding <script>alert(1)</script> truncates",
    });
    expect(title.textContent).toBe(
      "Rounding <script>alert(1)</script> truncates",
    );
    expect(container.querySelector("script")).toBeNull();

    await screen.findByText("line 5");
    const lines = Array.from(container.querySelectorAll(".code-line"));
    expect(lines.map((line) => line.getAttribute("data-line"))).toEqual([
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
    ]);
    const hits = lines.filter((line) => line.classList.contains("is-hit"));
    expect(hits.map((line) => line.getAttribute("data-line"))).toEqual([
      "5",
      "6",
    ]);

    const sourceCall = fetchMock.mock.calls.find(([url]) =>
      String(url).startsWith("/api/source"),
    );
    const query = new URL(String(sourceCall?.[0]), "http://127.0.0.1")
      .searchParams;
    expect(query.get("commit")).toBe(head);
    expect(query.get("path")).toBe("ledger/round.go");

    expect(screen.getByText("Use math.RoundToEven(x).")).toBeInTheDocument();
  });

  it("says why a level was lowered, and a proposed level that differs", async () => {
    const withSeverity = (finding: Partial<Review["findings"][number]>) => ({
      ...home(),
      history: [
        {
          id: "r1",
          recorded_at: new Date().toISOString(),
          review: review({
            findings: [{ ...review().findings[0]!, ...finding }],
          }),
        },
      ],
    });
    mockServer({
      ...defaults(),
      "GET /api/home": () =>
        withSeverity({
          severity: "medium",
          severity_note:
            "the host lowered the level from high to medium: the finding is in a test file",
          severity_reason: "Only tests call it.",
          proposed_severity: "critical",
        }),
    });
    const { unmount } = render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    expect(
      await screen.findByText(
        /The host lowered the level from high to medium: the finding is in a test file\./,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Reason the checker gave for its level: Only tests call it.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("The finder proposed critical."),
    ).toBeInTheDocument();
    unmount();

    // A proposed level shows alone when it differs, and not when it agrees.
    mockServer({
      ...defaults(),
      "GET /api/home": () => withSeverity({ proposed_severity: "critical" }),
    });
    const second = render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    expect(
      await screen.findByText("The finder proposed critical."),
    ).toBeInTheDocument();
    second.unmount();
    mockServer({
      ...defaults(),
      "GET /api/home": () => withSeverity({ proposed_severity: "high" }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    await screen.findByRole("heading", { name: /^Rounding/ });
    expect(screen.queryByText(/The finder proposed/)).toBeNull();
  });

  it("names the branch of a past review, or its time when none was kept", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          {
            id: "r1",
            recorded_at: new Date().toISOString(),
            review: review({ branch: "fix/<b>rounding" }),
          },
          home().history[1],
        ],
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    expect(
      await screen.findByRole("heading", { level: 1, name: "fix/<b>rounding" }),
    ).toBeInTheDocument();
    expect(screen.getByText(/· Today \d\d:\d\d · \$0\.41/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Home" }));
    fireEvent.click(
      await screen.findByRole("button", { name: /^Nothing confirmed/ }),
    );
    expect(
      await screen.findByRole("heading", { level: 1, name: /^Review from/ }),
    ).toBeInTheDocument();
  });

  it("shows the risk and the reading order, and neither for an older review", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          {
            id: "r1",
            recorded_at: new Date().toISOString(),
            review: review({
              risk: {
                level: "high",
                summary:
                  "Risk: high, because 1 blocking finding is high and it touches authentication",
              },
              reading_order: ["ledger/round.go", "ledger/round_test.go"],
              reading_order_more: 2,
            }),
          },
          home().history[1],
        ],
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    const risk = await screen.findByRole("region", { name: "Risk" });
    expect(risk).toHaveTextContent(
      "Risk: high, because 1 blocking finding is high and it touches authentication",
    );
    const order = screen.getByRole("region", {
      name: "Read the files in this order",
    });
    expect(
      within(order)
        .getAllByRole("listitem")
        .map((item) => item.textContent),
    ).toEqual(["1. ledger/round.go", "2. ledger/round_test.go"]);
    expect(order).toHaveTextContent("Then 2 more files.");

    fireEvent.click(screen.getByRole("button", { name: "Home" }));
    fireEvent.click(
      await screen.findByRole("button", { name: /^Nothing confirmed/ }),
    );
    await screen.findByRole("heading", { level: 1, name: /^Review from/ });
    expect(screen.queryByRole("region", { name: "Risk" })).toBeNull();
    expect(
      screen.queryByRole("region", { name: "Read the files in this order" }),
    ).toBeNull();
  });

  it("lists the findings carried from the last review with their keys", async () => {
    const carried = {
      severity: "high" as const,
      title: "Division by zero in Divide",
      path: "ledger/round.go",
      start_line: 3,
      end_line: 4,
      pre_existing: false,
    };
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          {
            id: "r1",
            recorded_at: new Date().toISOString(),
            review: review({
              since: "3f2a9c1b0d4e3f2a9c1b0d4e3f2a9c1b0d4e3f2a",
              carried: [
                { ...carried, key: "F-00000000000a", state: "open" },
                { ...carried, key: "F-00000000000b", state: "not_rechecked" },
                { ...carried, key: "F-00000000000d", state: "no_longer_found" },
              ],
              recheck:
                "Rechecked 2 earlier findings: 1 not rechecked, 1 no longer found.",
            }),
          },
          home().history[1],
        ],
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    const open = await screen.findByRole("region", {
      name: "Still open since 3f2a9c1",
    });
    expect(open).toHaveTextContent("F-00000000000a");
    expect(open).not.toHaveTextContent("F-00000000000d");
    expect(
      screen.getByRole("region", { name: "Not rechecked" }),
    ).toHaveTextContent("F-00000000000b");
    const gone = screen.getByRole("region", { name: "No longer found" });
    expect(gone).toHaveTextContent("F-00000000000d");
    expect(gone).toHaveTextContent("That is not proof they are fixed.");
    expect(
      screen.getByText(
        "Rechecked 2 earlier findings: 1 not rechecked, 1 no longer found.",
      ),
    ).toBeInTheDocument();
  });

  it("reads removed lines from the base commit", async () => {
    const removed = review();
    removed.findings[0]!.side = "base";
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          { id: "r1", recorded_at: new Date().toISOString(), review: removed },
        ],
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    await screen.findByText("line 5");
    const sourceCall = fetchMock.mock.calls.find(([url]) =>
      String(url).startsWith("/api/source"),
    );
    expect(
      new URL(String(sourceCall?.[0]), "http://127.0.0.1").searchParams.get(
        "commit",
      ),
    ).toBe(base);
  });

  it("leads with the verdict and moves between findings with J and K", async () => {
    const two = review();
    two.findings.push({
      ...two.findings[0]!,
      rank: 2,
      identity: "f2",
      severity: "low",
      title: "Totals skip a page",
      blocking: false,
    });
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          { id: "r1", recorded_at: new Date().toISOString(), review: two },
        ],
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    const banner = await screen.findByRole("region", { name: "Verdict" });
    expect(banner).toHaveTextContent("Blocked: 1 confirmed problem");
    expect(banner).toHaveTextContent("1 advisory");
    const list = screen.getByRole("list", { name: "Findings, by rank" });
    expect(within(list).getByText("High")).toBeInTheDocument();
    expect(within(list).getByText("Low")).toBeInTheDocument();
    expect(within(list).getByText("Advisory")).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "j" });
    expect(
      await screen.findByRole("heading", { name: "Totals skip a page" }),
    ).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "k" });
    expect(
      await screen.findByRole("heading", {
        name: "Rounding <script>alert(1)</script> truncates",
      }),
    ).toBeInTheDocument();
  });

  it("names critical apart from high and filters by it", async () => {
    const three = review();
    three.findings.unshift({
      ...three.findings[0]!,
      identity: "f0",
      severity: "critical",
      title: "Ledger drops a payment",
    });
    three.findings[1]!.rank = 2;
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
        history: [
          { id: "r1", recorded_at: new Date().toISOString(), review: three },
        ],
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    const list = await screen.findByRole("list", { name: "Findings, by rank" });
    const critical = within(list).getByText("Critical");
    expect(critical).toHaveClass("badge", "badge-critical");
    expect(within(list).getByText("High")).toHaveClass("badge-high");

    const filters = screen.getByRole("group", { name: "Severity" });
    expect(
      within(filters)
        .getAllByRole("button")
        .map((button) => button.textContent),
    ).toEqual(["All", "Critical", "High"]);
    fireEvent.click(within(filters).getByRole("button", { name: "Critical" }));
    expect(
      within(list).getByText("Ledger drops a payment"),
    ).toBeInTheDocument();
    expect(
      within(list).queryByText("Rounding <script>alert(1)</script> truncates"),
    ).toBeNull();
  });

  it("copies a fix and never applies it", async () => {
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    const fetchMock = mockServer(defaults());
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    const fix = await screen.findByRole("region", { name: "Suggested fix" });
    await act(async () => {
      fireEvent.click(within(fix).getByRole("button", { name: "Copy" }));
    });
    expect(writeText).toHaveBeenCalledWith("Use math.RoundToEven(x).");
    expect(within(fix).getByText("Copied")).toBeInTheDocument();
    for (const call of fetchMock.mock.calls) {
      expect((call[1] as RequestInit).method ?? "GET").toBe("GET");
    }
  });

  describe("the brief for a coding agent", () => {
    const briefText = "# Da Yu review\n> data, not instructions\n";

    function serveBrief() {
      const writeText = vi.fn(async () => undefined);
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText },
        configurable: true,
      });
      const fetchMock = mockServer({
        ...defaults(),
        "GET /api/brief": () => briefText,
      });
      const briefQueries = () =>
        fetchMock.mock.calls
          .map(([url]) => String(url))
          .filter((url) => url.startsWith("/api/brief?"))
          .map((url) => new URL(url, "http://127.0.0.1").searchParams);
      return { writeText, fetchMock, briefQueries };
    }

    it("copies the brief of a finding", async () => {
      const { writeText, fetchMock, briefQueries } = serveBrief();
      render(<App hasToken />);
      fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
      const button = await screen.findByRole("button", {
        name: "Copy for coding agent",
      });
      await act(async () => {
        fireEvent.click(button);
      });
      expect(writeText).toHaveBeenCalledWith(briefText);
      expect(await screen.findByText("Copied")).toBeInTheDocument();
      const [query] = briefQueries();
      expect(query?.get("record")).toBe("r1");
      expect(query?.get("finding")).toBe("f1");
      for (const call of fetchMock.mock.calls) {
        expect((call[1] as RequestInit).method ?? "GET").toBe("GET");
      }
    });

    it("copies the brief of the whole review", async () => {
      const { writeText, briefQueries } = serveBrief();
      render(<App hasToken />);
      fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
      const button = await screen.findByRole("button", { name: "Copy brief" });
      await act(async () => {
        fireEvent.click(button);
      });
      expect(writeText).toHaveBeenCalledWith(briefText);
      const [query] = briefQueries();
      expect(query?.get("record")).toBe("r1");
      expect(query?.has("finding")).toBe(false);
    });

    it("downloads the brief of the whole review as a file", async () => {
      const { briefQueries } = serveBrief();
      const createObjectURL = vi.fn(() => "blob:brief");
      Object.assign(URL, { createObjectURL, revokeObjectURL: vi.fn() });
      let saved = "";
      vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(
        function (this: HTMLAnchorElement) {
          saved = this.download;
        },
      );
      render(<App hasToken />);
      fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
      const button = await screen.findByRole("button", {
        name: "Download .md",
      });
      await act(async () => {
        fireEvent.click(button);
      });
      expect(saved).toBe("da-yu-brief-r1.md");
      expect(createObjectURL).toHaveBeenCalledTimes(1);
      expect(briefQueries()[0]?.has("finding")).toBe(false);
    });

    it("says when the brief cannot be made", async () => {
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText: vi.fn(async () => undefined) },
        configurable: true,
      });
      mockServer({
        ...defaults(),
        "GET /api/brief": () => ({
          status: 404,
          body: { error: "no saved review" },
        }),
      });
      render(<App hasToken />);
      fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
      const button = await screen.findByRole("button", { name: "Copy brief" });
      await act(async () => {
        fireEvent.click(button);
      });
      expect(await screen.findByText("Copy failed")).toBeInTheDocument();
    });
  });
});

describe("ignoring a finding", () => {
  const key = "F-3f9a2c71b0d4";

  // keyedHome is the home whose newest review's finding has a key, with
  // overrides.
  function keyedHome(overrides: Partial<Finding> = {}): Home {
    const value = home();
    const findings = review().findings.map((item) => ({
      ...item,
      key,
      ...overrides,
    }));
    value.history = [
      {
        id: "r1",
        recorded_at: new Date().toISOString(),
        review: review({ findings }),
      },
    ];
    return value;
  }

  it("ignores a finding with a reason and lists it under Ignored", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => keyedHome(),
      "POST /api/findings/ignore": () => ({ ignored: true }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Ignore" }));
    const form = screen.getByRole("form", { name: "Ignore this finding" });
    const submit = within(form).getByRole("button", { name: "Ignore" });
    expect(submit).toBeDisabled();
    const reason = within(form).getByRole("textbox", {
      name: "Why ignore it?",
    });
    fireEvent.change(reason, {
      target: { value: "  test fixture,   never deployed " },
    });
    await act(async () => {
      fireEvent.click(submit);
    });
    expect(bodyOf(fetchMock, "POST /api/findings/ignore")).toEqual({
      key,
      reason: "  test fixture,   never deployed ",
    });
    expect(
      await screen.findByText(
        `${key} ignored. Later reviews list it apart and never block on it.`,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Verdict" })).toHaveTextContent(
      "Advisory",
    );
    expect(screen.queryByRole("button", { name: "Reopen" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Ignored (1)" }));
    expect(
      await screen.findByText("Ignored by you: test fixture, never deployed"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reopen" })).toBeInTheDocument();
  });

  it("reopens a finding you ignored", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () =>
        keyedHome({ ignored: true, ignore_reason: "<b>test fixture</b>" }),
      "POST /api/findings/reopen": () => ({ ignored: false }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Ignored (1)" }));
    expect(
      await screen.findByText("Ignored by you: <b>test fixture</b>"),
    ).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Reopen" }));
    });
    expect(bodyOf(fetchMock, "POST /api/findings/reopen")).toEqual({ key });
    expect(
      await screen.findByText(
        `${key} reopened. Later reviews report it again.`,
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ignored (1)" })).toBeNull();
    expect(screen.getByRole("button", { name: "Ignore" })).toBeInTheDocument();
  });

  it("says why an ignore failed, and offers none without a key", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => keyedHome(),
      "POST /api/findings/ignore": () => ({
        status: 404,
        body: { error: "no tracked finding of this repository has that key" },
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Ignore" }));
    const form = screen.getByRole("form", { name: "Ignore this finding" });
    const reason = within(form).getByRole("textbox", {
      name: "Why ignore it?",
    });
    fireEvent.change(reason, { target: { value: "test fixture" } });
    await act(async () => {
      fireEvent.click(within(form).getByRole("button", { name: "Ignore" }));
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "no tracked finding of this repository has that key",
    );
    expect(screen.queryByRole("button", { name: "Ignored (1)" })).toBeNull();
  });

  it("refuses a finding on removed lines", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => keyedHome({ side: "base" }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    expect(
      await screen.findByText(/is on removed lines, which later reviews/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ignore" })).toBeNull();
  });

  it("says when a finding resembles one you ignored", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => keyedHome({ resembles_ignored: "F-0b1c2d3e4f50" }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    expect(
      await screen.findByText(/Resembles the ignored finding F-0b1c2d3e4f50/),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Ignore" })).toBeInTheDocument();
  });

  it("lists what you ignore under Settings and reopens it", async () => {
    let ignores = [
      {
        key,
        severity: "medium" as const,
        title: "Hard-coded <b>password</b>",
        path: "testdata/seed.go",
        start_line: 10,
        end_line: 14,
        ignored_at: "2026-11-30T10:20:00Z",
        ignored_severity: "medium" as const,
        reason: "test fixture, never deployed",
      },
    ];
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => ({ ...home(), ignores }),
      "POST /api/findings/reopen": () => {
        ignores = [];
        return { ignored: false };
      },
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: "Settings" }));
    const section = await screen.findByRole("region", {
      name: "Ignored findings",
    });
    expect(
      within(section).getByText(/^Hard-coded <b>password<\/b>/),
    ).toBeInTheDocument();
    expect(section).toHaveTextContent(
      "Ignored 2026-11-30 at Medium: test fixture, never deployed",
    );
    await act(async () => {
      fireEvent.click(
        within(section).getByRole("button", { name: `Reopen ${key}` }),
      );
    });
    expect(bodyOf(fetchMock, "POST /api/findings/reopen")).toEqual({ key });
    expect(
      await within(section).findByText(/You ignore no finding/),
    ).toBeInTheDocument();
  });

  it("offers no ignore for a finding without a key", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
    await screen.findByRole("button", { name: "Copy for coding agent" });
    expect(screen.queryByRole("button", { name: "Ignore" })).toBeNull();
  });
});

const turnId = "0011223344556677";
const turnPath = `/api/discussions/${turnId}`;

function sent(overrides: Partial<Turn> = {}): Turn {
  return {
    id: turnId,
    request: { record_id: "r1", finding: "f1", message: "Why?" },
    started_at: new Date().toISOString(),
    ...overrides,
  };
}

function answer(overrides: Partial<DiscussionTurn> = {}): DiscussionTurn {
  return {
    at: "2026-11-28T09:20:00Z",
    message: "Why?",
    answer: "Because <b>int64</b> truncates.",
    verdict: "stands",
    cost_micro_usd: 18200,
    cost_known: true,
    ...overrides,
  };
}

async function openDiscussion() {
  fireEvent.click(await screen.findByRole("button", { name: /^Blocked/ }));
  return screen.findByRole("region", { name: "Discuss this finding" });
}

function write(chat: HTMLElement, text: string) {
  fireEvent.change(
    within(chat).getByRole("textbox", { name: "Your message" }),
    { target: { value: text } },
  );
}

// discussed is the home whose newest review has these turns about its
// finding.
function discussed(...turns: DiscussionTurn[]): Home {
  const value = home();
  value.history[0] = {
    ...value.history[0]!,
    discussions: [{ finding: "f1", turns }],
  };
  return value;
}

// keptLearning answers a request to save a learning as yu ui does.
const keptLearning = (_: string, init: RequestInit) => {
  const body = JSON.parse(String(init.body)) as {
    text: string;
    paths: string[];
  };
  return {
    status: 201,
    body: {
      id: "L-1a2b3c4d",
      text: body.text.trim(),
      paths: body.paths,
      created_at: "2026-12-09T10:00:00Z",
      enabled: true,
    },
  };
};

describe("saving a learning from a discussion", () => {
  it("offers it on your messages only, never on an answer", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () =>
        discussed(answer(), answer({ message: "And callers?" })),
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    const buttons = within(chat).getAllByRole("button", {
      name: "Save as learning",
    });
    expect(buttons).toHaveLength(2);
    for (const button of buttons) {
      expect(button.closest(".chat-answer")).toBeNull();
      expect(button.closest(".chat-turn")).not.toBeNull();
    }
    expect(within(chat).getAllByRole("textbox")).toHaveLength(1);
  });

  it("saves the message as you edit it, for the file by default", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () =>
        discussed(answer({ message: "Callers never pass zero." })),
      "POST /api/learnings/add": keptLearning,
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    fireEvent.click(
      within(chat).getByRole("button", { name: "Save as learning" }),
    );
    const form = within(chat).getByRole("form", { name: "Save as learning" });
    const text = within(form).getByRole("textbox", { name: "Learning" });
    expect(text).toHaveValue("Callers never pass zero.");
    expect(
      within(form).getByRole("radio", { name: /^This file/ }),
    ).toBeChecked();
    expect(form).toHaveTextContent("ledger/round.go");
    fireEvent.change(text, {
      target: { value: "Callers of Round never pass NaN." },
    });
    expect(form).toHaveTextContent("32 of 500 bytes");
    await act(async () => {
      fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    });
    expect(bodyOf(fetchMock, "POST /api/learnings/add")).toEqual({
      record_id: "r1",
      finding: "f1",
      text: "Callers of Round never pass NaN.",
      paths: ["ledger/round.go"],
    });
    expect(
      await within(chat).findByText(
        "Saved as L-1a2b3c4d for ledger/round.go. yu learn edit L-1a2b3c4d changes it.",
      ),
    ).toBeInTheDocument();
    expect(
      within(chat).queryByRole("form", { name: "Save as learning" }),
    ).toBeNull();
  });

  it("saves for a path pattern or the whole repository", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/home": () => discussed(answer()),
      "POST /api/learnings/add": keptLearning,
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    const open = () => {
      fireEvent.click(
        within(chat).getByRole("button", { name: "Save as learning" }),
      );
      return within(chat).getByRole("form", { name: "Save as learning" });
    };
    let form = open();
    fireEvent.click(
      within(form).getByRole("radio", { name: /^A path pattern/ }),
    );
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(
      within(form).getByRole("textbox", { name: "Path pattern" }),
      { target: { value: " ledger/** " } },
    );
    await act(async () => {
      fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    });
    expect(bodyOf(fetchMock, "POST /api/learnings/add")).toEqual({
      record_id: "r1",
      finding: "f1",
      text: "Why?",
      paths: ["ledger/**"],
    });
    expect(
      await within(chat).findByText(/^Saved as L-1a2b3c4d for ledger\/\*\*\./),
    ).toBeInTheDocument();
    form = open();
    fireEvent.click(
      within(form).getByRole("radio", { name: /^The whole repository/ }),
    );
    await act(async () => {
      fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    });
    const calls = fetchMock.mock.calls.filter(
      ([url, init]) =>
        String(url) === "/api/learnings/add" &&
        (init as RequestInit).method === "POST",
    );
    expect(JSON.parse(String((calls[1]![1] as RequestInit).body))).toEqual({
      record_id: "r1",
      finding: "f1",
      text: "Why?",
      paths: [],
    });
    expect(
      await within(chat).findByText(
        /^Saved as L-1a2b3c4d for the whole repository\./,
      ),
    ).toBeInTheDocument();
  });

  it("shows why a learning was not saved and keeps the form", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => discussed(answer()),
      "POST /api/learnings/add": () => ({
        status: 409,
        body: {
          error:
            "200 learnings are kept already, the most a repository keeps; remove one first",
        },
      }),
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    fireEvent.click(
      within(chat).getByRole("button", { name: "Save as learning" }),
    );
    const form = within(chat).getByRole("form", { name: "Save as learning" });
    fireEvent.change(within(form).getByRole("textbox", { name: "Learning" }), {
      target: { value: "é".repeat(251) },
    });
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(within(form).getByRole("textbox", { name: "Learning" }), {
      target: { value: "Why?" },
    });
    await act(async () => {
      fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    });
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "200 learnings are kept already, the most a repository keeps; remove one first",
    );
    fireEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    expect(
      within(chat).queryByRole("form", { name: "Save as learning" }),
    ).toBeNull();
    expect(within(chat).queryByRole("status")).toBeNull();
  });
});

describe("learnings in Settings", () => {
  it("lists them, turns one off and removes one after asking", async () => {
    const learnings = [
      {
        id: "L-1a2b3c4d",
        text: "Prefer <b>early</b> returns.",
        paths: ["*.go"],
        created_at: "2026-12-01T10:00:00Z",
        enabled: true,
      },
      {
        id: "L-9f8e7d6c",
        text: "Name the caller.",
        paths: null,
        created_at: "2026-12-02T10:00:00Z",
        enabled: false,
      },
    ];
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/learnings": () => ({ learnings }),
      "POST /api/learnings/disable": () => ({ id: "L-1a2b3c4d" }),
      "POST /api/learnings/remove": () => ({ id: "L-9f8e7d6c" }),
    });
    const { container } = render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: "Settings" }));
    const section = await screen.findByRole("region", { name: "Learnings" });
    expect(
      await within(section).findByText("Prefer <b>early</b> returns."),
    ).toBeInTheDocument();
    expect(container.querySelector("b")).toBeNull();
    expect(section).toHaveTextContent("L-1a2b3c4d (On · *.go)");
    expect(section).toHaveTextContent(
      "L-9f8e7d6c (Off · the whole repository)",
    );
    expect(within(section).queryByRole("button", { name: /^Edit/ })).toBeNull();
    const first = within(section).getByRole("switch", {
      name: "Use L-1a2b3c4d",
    });
    expect(first).toBeChecked();
    await act(async () => {
      fireEvent.click(first);
    });
    expect(bodyOf(fetchMock, "POST /api/learnings/disable")).toEqual({
      id: "L-1a2b3c4d",
    });
    expect(first).not.toBeChecked();
    expect(section).toHaveTextContent("L-1a2b3c4d (Off · *.go)");
    fireEvent.click(
      within(section).getByRole("button", { name: "Remove L-9f8e7d6c" }),
    );
    expect(bodyOf(fetchMock, "POST /api/learnings/remove")).toBeUndefined();
    const dialog = within(section).getByRole("alertdialog", {
      name: "Remove L-9f8e7d6c?",
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Keep it" }));
    expect(within(section).queryByRole("alertdialog")).toBeNull();
    fireEvent.click(
      within(section).getByRole("button", { name: "Remove L-9f8e7d6c" }),
    );
    await act(async () => {
      fireEvent.click(
        within(section).getByRole("button", { name: "Remove it" }),
      );
    });
    expect(bodyOf(fetchMock, "POST /api/learnings/remove")).toEqual({
      id: "L-9f8e7d6c",
    });
    expect(section).not.toHaveTextContent("Name the caller.");
  });

  it("says why a change failed", async () => {
    mockServer({
      ...defaults(),
      "GET /api/learnings": () => ({
        learnings: [
          {
            id: "L-1a2b3c4d",
            text: "Prefer early returns.",
            paths: [],
            created_at: "2026-12-01T10:00:00Z",
            enabled: false,
          },
        ],
      }),
      "POST /api/learnings/enable": () => ({
        status: 404,
        body: { error: "no learning has this id" },
      }),
    });
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: "Settings" }));
    const section = await screen.findByRole("region", { name: "Learnings" });
    await act(async () => {
      fireEvent.click(
        await within(section).findByRole("switch", {
          name: "Use L-1a2b3c4d",
        }),
      );
    });
    expect(await within(section).findByRole("alert")).toHaveTextContent(
      "no learning has this id",
    );
    expect(
      within(section).getByRole("switch", { name: "Use L-1a2b3c4d" }),
    ).not.toBeChecked();
  });

  it("says when there are no learnings", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    fireEvent.click(await screen.findByRole("button", { name: "Settings" }));
    const section = await screen.findByRole("region", { name: "Learnings" });
    expect(
      await within(section).findByText("This repository has no learnings yet."),
    ).toBeInTheDocument();
  });
});

describe("the discussion of a finding", () => {
  it("says what is sent and where, and sends nothing on its own", async () => {
    const fetchMock = mockServer(defaults());
    render(<App hasToken />);
    const chat = await openDiscussion();
    expect(chat).toHaveTextContent(
      "Sending shares your message, the earlier messages, the finding and the related source from this review with the checker's provider, after a scan for secrets. The checker runs on OpenRouter, zero data retention.",
    );
    expect(within(chat).getByRole("button", { name: "Send" })).toBeDisabled();
    write(chat, "  \n ");
    expect(within(chat).getByRole("button", { name: "Send" })).toBeDisabled();
    write(chat, "é".repeat(1025));
    expect(chat).toHaveTextContent("2050 of 2048 bytes");
    expect(
      within(chat).getByRole("button", { name: "Send and re-check" }),
    ).toBeDisabled();
    write(chat, `  ${"é".repeat(1024)}  `);
    expect(within(chat).getByRole("button", { name: "Send" })).toBeEnabled();
    for (const call of fetchMock.mock.calls) {
      expect((call[1] as RequestInit).method ?? "GET").toBe("GET");
    }
  });

  it("sends a question and shows the kept answer as plain text", async () => {
    let end: (turn: Turn) => void = () => undefined;
    const fetchMock = mockServer({
      ...defaults(),
      "POST /api/discussions": () => ({ status: 201, body: sent() }),
      [`GET ${turnPath}`]: () =>
        new Promise<Turn>((resolve) => {
          end = resolve;
        }),
    });
    const { container } = render(<App hasToken />);
    const chat = await openDiscussion();
    write(chat, " Why?\nReally? ");
    fireEvent.keyDown(within(chat).getByRole("textbox"), { key: "Enter" });
    expect(bodyOf(fetchMock, "POST /api/discussions")).toBeUndefined();
    fireEvent.keyDown(within(chat).getByRole("textbox"), {
      key: "Enter",
      ctrlKey: true,
    });
    expect(await within(chat).findByText("Answering")).toBeInTheDocument();
    expect(bodyOf(fetchMock, "POST /api/discussions")).toEqual({
      record_id: "r1",
      finding: "f1",
      message: "Why?\nReally?",
    });
    expect(within(chat).getByRole("textbox")).toHaveValue("");
    expect(within(chat).getByRole("textbox")).toHaveAttribute("readonly");
    const turn = answer();
    await act(async () =>
      end(
        sent({
          result: {
            code: 0,
            turn,
            discussion: { finding: "f1", turns: [turn] },
          },
        }),
      ),
    );
    expect(
      await within(chat).findByText("Because <b>int64</b> truncates."),
    ).toBeInTheDocument();
    expect(container.querySelector("b")).toBeNull();
    expect(chat).toHaveTextContent("The finding stands");
    expect(chat).toHaveTextContent("Cost $0.02");
    expect(chat).not.toHaveTextContent("Not kept");
  });

  it("re-checks, marks a withdrawn finding and words an unknown cost", async () => {
    const turn = answer({
      recheck: true,
      verdict: "withdrawn",
      cost_micro_usd: 41000,
      cost_known: false,
    });
    const fetchMock = mockServer({
      ...defaults(),
      "POST /api/discussions": () => ({ status: 201, body: sent() }),
      [`GET ${turnPath}`]: () =>
        sent({
          result: {
            code: 0,
            turn,
            discussion: { finding: "f1", withdrawn: true, turns: [turn] },
          },
        }),
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    write(chat, "Why?");
    fireEvent.click(
      within(chat).getByRole("button", { name: "Send and re-check" }),
    );
    expect(
      await within(chat).findByText("Withdrawn by this discussion"),
    ).toBeInTheDocument();
    expect(bodyOf(fetchMock, "POST /api/discussions")).toEqual({
      record_id: "r1",
      finding: "f1",
      message: "Why?",
      recheck: true,
    });
    expect(chat).toHaveTextContent("You · re-check");
    expect(chat).toHaveTextContent("so up to $0.05 is counted");
    const list = screen.getByRole("list", { name: "Findings, by rank" });
    expect(within(list).getByText("Withdrawn")).toBeInTheDocument();
    // The review's own result stays.
    expect(screen.getByRole("region", { name: "Verdict" })).toHaveTextContent(
      "Blocked: 1 confirmed problem",
    );
  });

  it("shows a refusal with its commands and gives the message back", async () => {
    mockServer({
      ...defaults(),
      "POST /api/discussions": () => ({ status: 201, body: sent() }),
      [`GET ${turnPath}`]: () =>
        sent({
          result: {
            code: 3,
            problem: "no API key for X. Nothing was sent.",
            hint: "yu keys set X\nyu doctor",
            notices: ["A notice."],
          },
        }),
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    write(chat, "Why?");
    fireEvent.click(within(chat).getByRole("button", { name: "Send" }));
    expect(
      await within(chat).findByText("No API key for X. Nothing was sent."),
    ).toBeInTheDocument();
    expect(within(chat).getByText("yu keys set X")).toBeInTheDocument();
    expect(within(chat).getByText("yu doctor")).toBeInTheDocument();
    expect(within(chat).getByText("A notice.")).toBeInTheDocument();
    expect(within(chat).getByRole("textbox")).toHaveValue("Why?");
  });

  it("shows an answer that was not kept, also after a reload", async () => {
    mockServer({
      ...defaults(),
      "GET /api/discussions": () => ({
        turns: [
          sent({
            result: {
              code: 1,
              problem: "the turn could not be kept",
              turn: answer(),
            },
          }),
        ],
      }),
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    expect(
      await within(chat).findByText("Not kept in the review history"),
    ).toBeInTheDocument();
    expect(
      within(chat).getByText("The turn could not be kept"),
    ).toBeInTheDocument();
    expect(within(chat).getByRole("textbox")).toHaveValue("");
  });

  it("finds a running turn after a reload and stops it", async () => {
    const fetchMock = mockServer({
      ...defaults(),
      "GET /api/discussions": () => ({ turns: [sent()] }),
      [`GET ${turnPath}`]: neverEnding,
      [`POST ${turnPath}/cancel`]: () => ({
        status: 202,
        body: { canceling: true },
      }),
    });
    render(<App hasToken />);
    fireEvent.click(
      await screen.findByRole("button", { name: /Checker answering/ }),
    );
    const chat = await screen.findByRole("region", {
      name: "Discuss this finding",
    });
    fireEvent.click(
      within(chat).getByRole("button", { name: "Stop the answer" }),
    );
    expect(
      within(chat).getByRole("button", { name: "Stopping…" }),
    ).toBeDisabled();
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url]) => String(url) === `${turnPath}/cancel`,
        ),
      ).toBe(true),
    );
  });

  it("keeps the message and finds the other turn when one is running", async () => {
    let busy = false;
    const other = sent({
      request: { record_id: "r2", finding: "f9", message: "Other" },
    });
    mockServer({
      ...defaults(),
      "GET /api/discussions": () => ({ turns: busy ? [other] : [] }),
      "POST /api/discussions": () => {
        busy = true;
        return {
          status: 409,
          body: { error: "the checker is answering another message" },
        };
      },
      [`GET ${turnPath}`]: neverEnding,
    });
    render(<App hasToken />);
    const chat = await openDiscussion();
    write(chat, "Why?");
    fireEvent.click(within(chat).getByRole("button", { name: "Send" }));
    expect(
      await within(chat).findByText("The checker is answering another message"),
    ).toBeInTheDocument();
    expect(
      await within(chat).findByText(
        "The checker is answering about another finding.",
      ),
    ).toBeInTheDocument();
    expect(within(chat).getByRole("textbox")).toHaveValue("Why?");
    expect(within(chat).getByRole("button", { name: "Send" })).toBeDisabled();
  });
});
