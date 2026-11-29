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
import type { EventsPage, Home, Review } from "./types";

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
        next: ["trestle update"],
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

describe("token", () => {
  it("is removed from the address, sent as a header and never stored", async () => {
    // Node's own web storage can stand in for the browser's, so the check
    // is that nothing was written to any storage at all.
    const storageWrites = vi.spyOn(Storage.prototype, "setItem");
    window.history.replaceState(null, "", `/#token=${token}`);
    expect(takeToken()).toBe(true);
    expect(window.location.hash).toBe("");
    expect(window.location.pathname).toBe("/");
    expect(window.location.href).not.toContain(token);

    const fetchMock = mockServer(defaults());
    render(<App hasToken />);
    await screen.findByText("Recent reviews");

    expect(fetchMock).toHaveBeenCalled();
    for (const call of fetchMock.mock.calls) {
      const headers = (call[1] as RequestInit).headers as Record<
        string,
        string
      >;
      expect(headers.Authorization).toBe(`Bearer ${token}`);
      expect(String(call[0])).not.toContain(token);
    }
    expect(storageWrites).not.toHaveBeenCalled();
    expect(document.cookie).toBe("");
  });

  it("asks for the printed address without a token", () => {
    window.history.replaceState(null, "", "/");
    expect(takeToken()).toBe(false);
    const fetchMock = mockServer(defaults());
    render(<App hasToken={false} />);
    expect(
      screen.getByText("Open the address that trestle ui printed."),
    ).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("rejects a malformed token and still clears the address", () => {
    window.history.replaceState(null, "", "/#token=xyz");
    expect(takeToken()).toBe(false);
    expect(window.location.hash).toBe("");
  });

  it("shows the address page when the server refuses the token", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({ status: 401, body: { error: "no" } }),
    });
    render(<App hasToken />);
    expect(
      await screen.findByText("Open the address that trestle ui printed."),
    ).toBeInTheDocument();
  });
});

describe("home", () => {
  it("names the repository and shows one setup command without a setup", async () => {
    mockServer({
      ...defaults(),
      "GET /api/home": () => ({
        ...home(),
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
      }),
    });
    render(<App hasToken />);
    expect(
      await screen.findByRole("heading", { level: 1, name: "ledger · main" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/0 commits/)).not.toBeInTheDocument();
    expect(screen.getAllByText("trestle init")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Setup" }));
    expect(screen.getAllByText("trestle init")).toHaveLength(1);
  });

  it("renders the branch, the setup rows and the history", async () => {
    mockServer(defaults());
    render(<App hasToken />);
    expect(await screen.findByText("fix/rounding → main")).toBeInTheDocument();
    expect(screen.getByText("3 commits · 4 files changed")).toBeInTheDocument();
    expect(
      screen.getByText("OpenRouter, zero data retention"),
    ).toBeInTheDocument();
    expect(screen.getByText("trestle update")).toBeInTheDocument();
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
      await screen.findByText("No problems found by doctor."),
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
    ).toHaveAttribute("value", "3");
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
          hint: "trestle init\ntrestle doctor",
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
    expect(screen.getByText("trestle init")).toBeInTheDocument();
    expect(screen.getByText("trestle doctor")).toBeInTheDocument();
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
});
