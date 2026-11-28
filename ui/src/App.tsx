import { useCallback, useEffect, useRef, useState } from "react";
import {
  ApiError,
  cancelReview,
  currentReview,
  getDoctor,
  getHome,
  isAbort,
  isUnauthorized,
  reviewEvents,
  startReview,
} from "./api";
import { Doctor, SetupInfo } from "./Doctor";
import { Findings } from "./Findings";
import { recordedWhen } from "./format";
import { HomeScreen } from "./Home";
import { Diamond, RunningIcon } from "./Icons";
import { ReviewProgress, type RunState } from "./ReviewProgress";
import { StartReview } from "./StartReview";
import type {
  HistoryRecord,
  Home,
  Review,
  ReviewRequest,
  Section,
} from "./types";

type Screen = "home" | "start" | "review" | "findings" | "doctor" | "setup";

// retryDelay is how long the events loop waits after a failed request.
export const retryDelay = 2000;

function message(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function wait(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const timer = window.setTimeout(resolve, ms);
    signal.addEventListener("abort", () => {
      window.clearTimeout(timer);
      resolve();
    });
  });
}

export function NoToken() {
  return (
    <main className="no-token">
      <p className="brand">
        <Diamond /> Open Trestle
      </p>
      <h1>Open the address that trestle ui printed.</h1>
    </main>
  );
}

export function App({ hasToken }: { hasToken: boolean }) {
  const [unauthorized, setUnauthorized] = useState(!hasToken);
  const [screen, setScreen] = useState<Screen>("home");
  const [home, setHome] = useState<Home | null>(null);
  const [homeError, setHomeError] = useState("");
  const [doctor, setDoctor] = useState<Section[] | null>(null);
  const [doctorError, setDoctorError] = useState("");
  const [checking, setChecking] = useState(false);
  const [run, setRun] = useState<RunState | null>(null);
  const [starting, setStarting] = useState(false);
  const [startProblem, setStartProblem] = useState("");
  const [conflict, setConflict] = useState(false);
  const [shown, setShown] = useState<{ review: Review; when: string } | null>(
    null,
  );
  const screenRef = useRef(screen);
  screenRef.current = screen;
  const mainRef = useRef<HTMLElement>(null);

  const fail = useCallback((error: unknown): boolean => {
    if (isUnauthorized(error)) {
      setUnauthorized(true);
      return true;
    }
    return false;
  }, []);
  const onUnauthorized = useCallback(() => setUnauthorized(true), []);

  const loadHome = useCallback(() => {
    setHomeError("");
    getHome().then(setHome, (error: unknown) => {
      if (!fail(error)) {
        setHomeError(message(error));
      }
    });
  }, [fail]);

  const loadDoctor = useCallback(() => {
    setChecking(true);
    setDoctorError("");
    getDoctor()
      .then(setDoctor, (error: unknown) => {
        if (!fail(error)) {
          setDoctorError(message(error));
        }
      })
      .finally(() => setChecking(false));
  }, [fail]);

  const attach = useCallback((id: string, note: string) => {
    setRun({
      id,
      note,
      startedAt: Date.now(),
      events: [],
      done: false,
      lost: false,
      stopping: false,
    });
  }, []);

  useEffect(() => {
    if (!hasToken) {
      return;
    }
    loadHome();
    currentReview().then(
      (id) => {
        if (id !== "") {
          setRun((existing) =>
            existing
              ? existing
              : {
                  id,
                  note: "",
                  startedAt: Date.now(),
                  events: [],
                  done: false,
                  lost: false,
                  stopping: false,
                },
          );
        }
      },
      (error: unknown) => {
        fail(error);
      },
    );
  }, [hasToken, loadHome, fail]);

  // The events loop: long polls the run's events until it is done.
  const runId = run?.id ?? "";
  useEffect(() => {
    if (runId === "") {
      return undefined;
    }
    const controller = new AbortController();
    const signal = controller.signal;
    let from = 0;
    setRun((current) =>
      current && current.id === runId ? { ...current, events: [] } : current,
    );
    (async () => {
      while (!signal.aborted) {
        try {
          const page = await reviewEvents(runId, from, signal);
          if (signal.aborted) {
            return;
          }
          from = page.next;
          const result = page.done
            ? (page.result ?? {
                code: 1,
                problem: "The review ended without a result.",
              })
            : undefined;
          setRun((current) =>
            current && current.id === runId
              ? {
                  ...current,
                  events:
                    page.events.length > 0
                      ? [...current.events, ...page.events]
                      : current.events,
                  lost: false,
                  done: page.done,
                  result,
                }
              : current,
          );
          if (result) {
            if (result.review) {
              setShown({ review: result.review, when: "Just now" });
              if (screenRef.current === "review") {
                setScreen("findings");
              }
            }
            loadHome();
            return;
          }
        } catch (error) {
          if (isAbort(error) || signal.aborted) {
            return;
          }
          if (fail(error)) {
            return;
          }
          if (error instanceof ApiError && error.status === 404) {
            setRun((current) =>
              current && current.id === runId
                ? {
                    ...current,
                    done: true,
                    result: {
                      code: 1,
                      problem: "trestle ui no longer knows this review.",
                    },
                  }
                : current,
            );
            return;
          }
          setRun((current) =>
            current && current.id === runId
              ? { ...current, lost: true }
              : current,
          );
          await wait(retryDelay, signal);
        }
      }
    })();
    return () => controller.abort();
  }, [runId, fail, loadHome]);

  useEffect(() => {
    mainRef.current?.focus({ preventScroll: true });
    window.scrollTo?.(0, 0);
  }, [screen]);

  const go = (next: Screen) => {
    if (next === "doctor") {
      loadDoctor();
    }
    if (next === "home") {
      loadHome();
    }
    if (next === "start") {
      setStartProblem("");
      setConflict(false);
    }
    setScreen(next);
  };

  const start = (request: ReviewRequest) => {
    setStarting(true);
    setStartProblem("");
    setConflict(false);
    startReview(request)
      .then(
        (id) => {
          attach(id, request.note ?? "");
          setScreen("review");
        },
        (error: unknown) => {
          if (fail(error)) {
            return;
          }
          setConflict(error instanceof ApiError && error.status === 409);
          setStartProblem(message(error));
        },
      )
      .finally(() => setStarting(false));
  };

  const watchCurrent = () => {
    currentReview().then(
      (id) => {
        if (id === "") {
          setStartProblem("No review is running now.");
          setConflict(false);
          return;
        }
        if (run?.id !== id) {
          attach(id, "");
        }
        setScreen("review");
      },
      (error: unknown) => {
        if (!fail(error)) {
          setStartProblem(message(error));
        }
      },
    );
  };

  const stop = () => {
    if (!run) {
      return;
    }
    setRun({ ...run, stopping: true });
    cancelReview(run.id).catch((error: unknown) => {
      fail(error);
      setRun((current) =>
        current ? { ...current, stopping: false } : current,
      );
    });
  };

  const openRecord = (record: HistoryRecord) => {
    setShown({ review: record.review, when: recordedWhen(record.recorded_at) });
    setScreen("findings");
  };

  const openFindings = () => {
    if (!shown && home && home.history[0]) {
      openRecord(home.history[0]);
      return;
    }
    setScreen("findings");
  };

  if (unauthorized) {
    return <NoToken />;
  }

  const running = run !== null && !run.done;
  const change = home?.change?.split(" · ")[0] ?? "";
  const nav: { screen: Screen; label: string; action: () => void }[] = [
    { screen: "home", label: "Home", action: () => go("home") },
    { screen: "findings", label: "Reviews", action: openFindings },
    { screen: "setup", label: "Setup", action: () => go("setup") },
    { screen: "doctor", label: "Doctor", action: () => go("doctor") },
  ];

  let body;
  switch (screen) {
    case "start":
      body = home ? (
        <StartReview
          home={home}
          busy={starting}
          problem={startProblem}
          conflict={conflict}
          onBack={() => go("home")}
          onStart={start}
          onWatch={watchCurrent}
        />
      ) : (
        <p className="muted">Loading…</p>
      );
      break;
    case "review":
      body = run ? (
        <ReviewProgress
          run={run}
          change={change}
          onHome={() => go("home")}
          onStop={stop}
          onFindings={() => setScreen("findings")}
        />
      ) : (
        <p className="muted">No review is running.</p>
      );
      break;
    case "findings":
      body = (
        <Findings
          review={shown?.review ?? null}
          when={shown?.when ?? ""}
          onHome={() => go("home")}
          onUnauthorized={onUnauthorized}
        />
      );
      break;
    case "doctor":
      body = (
        <Doctor
          sections={doctor}
          error={doctorError}
          checking={checking}
          onRun={loadDoctor}
        />
      );
      break;
    case "setup":
      body = <SetupInfo home={home} />;
      break;
    default:
      body = (
        <HomeScreen
          home={home}
          error={homeError}
          running={running}
          onRetry={loadHome}
          onStart={() => go("start")}
          onWatch={() => setScreen("review")}
          onOpen={openRecord}
          onDoctor={() => go("doctor")}
          onSetup={() => go("setup")}
        />
      );
  }

  return (
    <div className="app">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <header className="topbar">
        <p className="brand">
          <Diamond /> Open Trestle
        </p>
        {home && <p className="topbar-repo">{home.title}</p>}
      </header>
      <div className="frame">
        <nav aria-label="Main" className="sidebar">
          <ul>
            {run && (
              <li>
                <button
                  type="button"
                  className="nav-item"
                  aria-current={screen === "review" ? "page" : undefined}
                  onClick={() => setScreen("review")}
                >
                  {running ? <RunningIcon /> : null}
                  {running ? "Review running" : "Last review run"}
                </button>
              </li>
            )}
            {nav.map((item) => (
              <li key={item.screen}>
                <button
                  type="button"
                  className="nav-item"
                  aria-current={
                    screen === item.screen ||
                    (item.screen === "home" && screen === "start")
                      ? "page"
                      : undefined
                  }
                  onClick={item.action}
                >
                  {item.label}
                </button>
              </li>
            ))}
          </ul>
        </nav>
        <main
          id="main"
          ref={mainRef}
          tabIndex={-1}
          className={screen === "findings" ? "main main-wide" : "main"}
        >
          {body}
        </main>
      </div>
    </div>
  );
}
