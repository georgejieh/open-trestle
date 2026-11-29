import type {
  DiscussionRequest,
  EventsPage,
  Home,
  ReviewRequest,
  Section,
  SetupState,
  Turn,
} from "./types";

// The token lives only in this variable: never in storage, cookies, the
// address or a log.
let token = "";

// takeToken reads the token that trestle ui put after "#" in the address,
// keeps it in memory and removes it from the address. It reports whether
// a token was found.
export function takeToken(): boolean {
  const match = /^#token=([0-9a-f]{64})$/.exec(window.location.hash);
  if (window.location.hash !== "") {
    window.history.replaceState(null, "", "/");
  }
  token = match?.[1] ?? "";
  return token !== "";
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
  init: { method?: string; body?: unknown; signal?: AbortSignal } = {},
): Promise<T> {
  const headers: Record<string, string> = {
    Authorization: `Bearer ${token}`,
    Accept: "application/json",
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
    data = await response.json();
  } catch {
    data = null;
  }
  if (!response.ok) {
    const message =
      data !== null &&
      typeof data === "object" &&
      "error" in data &&
      typeof data.error === "string"
        ? data.error
        : `the request failed with status ${response.status}`;
    throw new ApiError(response.status, message);
  }
  if (data === null) {
    throw new ApiError(response.status, "trestle ui sent an empty answer");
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
    const timer = window.setTimeout(resolve, ms);
    signal.addEventListener("abort", () => {
      window.clearTimeout(timer);
      resolve();
    });
  });
}

export async function startReview(body: ReviewRequest): Promise<string> {
  const sent: ReviewRequest = {
    checks: body.checks,
    model_checks: body.model_checks,
  };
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
