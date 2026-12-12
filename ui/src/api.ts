import type {
  DiscussionRequest,
  EventsPage,
  Home,
  Learning,
  LearningRequest,
  ReviewRequest,
  Section,
  SetupState,
  Turn,
} from "./types";

// The token is in this variable, and in the session storage of the tab so
// that a reload of the tab keeps working. The browser keeps that storage for
// this origin and this tab only, and clears it when the tab is closed. The
// token is never in a cookie, the address after load or a log.
let token = "";
const tokenKey = "da-yu-token";
const tokenPattern = /^[0-9a-f]{64}$/;

// takeToken reads the token that yu ui put after "#" in the address and
// removes it from the address, or without one reads the token the tab kept.
// It reports whether a token was found.
export function takeToken(): boolean {
  const hash = window.location.hash;
  if (hash !== "") {
    window.history.replaceState(null, "", "/");
  }
  const given = hash.startsWith("#token=") ? hash.slice(7) : "";
  token = hash === "" ? keptToken() : given;
  if (!tokenPattern.test(token)) {
    token = "";
  }
  keepToken(token);
  return token !== "";
}

// keptToken and keepToken read and write the tab's copy of the token. A
// browser that refuses the storage keeps it in memory only, until a reload.
function keptToken(): string {
  try {
    return window.sessionStorage.getItem(tokenKey) ?? "";
  } catch {
    return "";
  }
}

function keepToken(value: string) {
  try {
    if (value === "") {
      window.sessionStorage.removeItem(tokenKey);
    } else {
      window.sessionStorage.setItem(tokenKey, value);
    }
  } catch {
    // Without the storage, a reload asks for the printed address again.
  }
}

export class ApiError extends Error {
  readonly status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

export function isAbort(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

async function request<T>(
  path: string,
  init: {
    method?: string;
    body?: unknown;
    signal?: AbortSignal;
    text?: boolean;
  } = {},
): Promise<T> {
  const headers: Record<string, string> = {
    Authorization: `Bearer ${token}`,
    Accept: init.text ? "text/markdown, application/json" : "application/json",
  };
  if (init.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  const response = await fetch(path, {
    method: init.method ?? "GET",
    headers,
    body: init.body === undefined ? undefined : JSON.stringify(init.body),
    signal: init.signal,
    cache: "no-store",
    credentials: "omit",
  });
  let data: unknown = null;
  try {
    data =
      init.text && response.ok ? await response.text() : await response.json();
  } catch {
    data = null;
  }
  if (response.status === 401) {
    // The tab does not keep a token that yu ui refuses.
    keepToken("");
  }
  if (!response.ok) {
    const message =
      data !== null &&
      typeof data === "object" &&
      "error" in data &&
      typeof data.error === "string"
        ? data.error
        : `yu ui answered with an error (HTTP ${response.status})`;
    throw new ApiError(response.status, message);
  }
  if (data === null) {
    throw new ApiError(response.status, "yu ui sent an empty answer");
  }
  return data as T;
}

export function getHome(): Promise<Home> {
  return request<Home>("/api/home");
}

// getDoctor runs the doctor checks, or with last reads the result of the
// last run of this session if there is one.
export function getDoctor(last = false): Promise<Section[]> {
  return request<Section[]>(last ? "/api/doctor?last" : "/api/doctor");
}

// errorText words a failed request.
export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

// retryDelay is how long a long poll waits after a failed request.
export const retryDelay = 2000;

export function wait(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    const done = () => {
      window.clearTimeout(timer);
      signal.removeEventListener("abort", done);
      resolve();
    };
    const timer = window.setTimeout(done, ms);
    signal.addEventListener("abort", done);
  });
}

export async function startReview(body: ReviewRequest): Promise<string> {
  const sent: ReviewRequest = {
    checks: body.checks,
    model_checks: body.model_checks,
  };
  if (body.kind !== undefined) {
    sent.kind = body.kind;
  }
  if (body.kind === "commits") {
    sent.base = (body.base ?? "").trim();
    const head = (body.head ?? "").trim();
    if (head !== "") {
      sent.head = head;
    }
  }
  if (body.note !== undefined && body.note.trim() !== "") {
    sent.note = body.note;
  }
  const answer = await request<{ id: string }>("/api/reviews", {
    method: "POST",
    body: sent,
  });
  return answer.id;
}

export async function currentReview(): Promise<string> {
  const answer = await request<{ id: string }>("/api/reviews/current");
  return answer.id;
}

export function reviewEvents(
  id: string,
  from: number,
  signal: AbortSignal,
): Promise<EventsPage> {
  return request<EventsPage>(
    `/api/reviews/${encodeURIComponent(id)}/events?from=${from}`,
    { signal },
  );
}

export async function cancelReview(id: string): Promise<void> {
  await request<unknown>(`/api/reviews/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
  });
}

export function sendTurn(body: DiscussionRequest): Promise<Turn> {
  return request<Turn>("/api/discussions", { method: "POST", body });
}

export async function listTurns(): Promise<Turn[]> {
  const answer = await request<{ turns: Turn[] }>("/api/discussions");
  return answer.turns;
}

export function readTurn(id: string, signal: AbortSignal): Promise<Turn> {
  return request<Turn>(`/api/discussions/${encodeURIComponent(id)}`, {
    signal,
  });
}

export async function cancelTurn(id: string): Promise<void> {
  await request<unknown>(`/api/discussions/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
  });
}

export async function getSource(
  commit: string,
  path: string,
): Promise<string[]> {
  const query = new URLSearchParams({ commit, path });
  const answer = await request<{ lines: string[] }>(`/api/source?${query}`);
  return answer.lines;
}

// getBrief reads the Markdown brief for a coding agent of the saved review
// recordId, or of one of its findings.
export function getBrief(recordId: string, finding = ""): Promise<string> {
  const query = new URLSearchParams({ record: recordId });
  if (finding !== "") {
    query.set("finding", finding);
  }
  return request<string>(`/api/brief?${query}`, { text: true });
}

// maxIgnoreReasonBytes bounds the reason for ignoring a finding.
export const maxIgnoreReasonBytes = 500;

// ignoreFinding ignores the tracked finding with key in later reviews.
export async function ignoreFinding(
  key: string,
  reason: string,
): Promise<void> {
  await request<unknown>("/api/findings/ignore", {
    method: "POST",
    body: { key, reason },
  });
}

// reopenFinding lifts the ignore of the tracked finding with key.
export async function reopenFinding(key: string): Promise<void> {
  await request<unknown>("/api/findings/reopen", {
    method: "POST",
    body: { key },
  });
}

// maxLearningBytes bounds the text of a learning.
export const maxLearningBytes = 500;

// saveLearning keeps text you wrote in a finding's discussion as a learning.
export function saveLearning(body: LearningRequest): Promise<Learning> {
  return request<Learning>("/api/learnings/add", { method: "POST", body });
}

export async function listLearnings(): Promise<Learning[]> {
  const answer = await request<{ learnings: Learning[] }>("/api/learnings");
  return answer.learnings;
}

// changeLearning turns the learning id on or off, or removes it.
export async function changeLearning(
  id: string,
  change: "enable" | "disable" | "remove",
): Promise<void> {
  await request<unknown>(`/api/learnings/${change}`, {
    method: "POST",
    body: { id },
  });
}

interface SetupAnswer {
  setup: SetupState | null;
}

export async function getSetup(): Promise<SetupState | null> {
  return (await request<SetupAnswer>("/api/setup")).setup;
}

export async function openSetup(): Promise<SetupState | null> {
  return (await request<SetupAnswer>("/api/setup", { method: "POST" })).setup;
}

export async function cancelSetup(session: string): Promise<void> {
  await request<unknown>("/api/setup/cancel", {
    method: "POST",
    body: { session },
  });
}

export type SetupAction =
  | { action: "answers"; step: number; answers: Record<string, string> }
  | { action: "key"; key: string }
  | { action: "change"; setting: string; value: string }
  | { action: "fetch"; question: string }
  | { action: "reload" }
  | { action: "signin" }
  | { action: "chatgpt/start" | "chatgpt/use"; value: string }
  | { action: "chatgpt/status" | "chatgpt/cancel" | "chatgpt/sign-out" }
  | { action: "save"; probe: boolean };

// sendSetup sends one request for the session and revision shown.
export async function sendSetup(
  session: string,
  revision: number,
  { action, ...fields }: SetupAction,
): Promise<SetupState | null> {
  const answer = await request<SetupAnswer>(`/api/setup/${action}`, {
    method: "POST",
    body: { session, revision, ...fields },
  });
  return answer.setup;
}
