import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  ApiError,
  cancelReview,
  currentReview,
  errorText,
  getDoctor,
  getHome,
  isAbort,
  isUnauthorized,
  retryDelay,
  reviewEvents,
  startReview,
  wait,
} from "./api";
import { Doctor } from "./Doctor";
import { Findings, typing, type Shown, type Target } from "./Findings";
import {
  location,
  modifierName,
  recordedWhen,
  splitChange,
  verdict,
} from "./format";
import { HomeScreen } from "./Home";
import {
  AlertIcon,
  CheckIcon,
  DoctorIcon,
  HomeIcon,
  Mark,
  PlayIcon,
  ProgressRing,
  ReviewsIcon,
  RunningIcon,
  SearchIcon,
  SettingsIcon,
  SetupIcon,
} from "./Icons";
import { Skeleton } from "./parts";
import { readEvents, type Plan } from "./progress";
import { endOf, ReviewProgress, type RunState } from "./ReviewProgress";
import { isSearchKey, SearchDialog, type SearchCommand } from "./Search";
import { Settings } from "./Settings";
import { SetupFlow, SetupScreen } from "./Setup";
import { useSetup } from "./useSetup";
import { StartReview } from "./StartReview";
import { useTurns } from "./turns";
import type {
  HistoryRecord,
  Home,
  Result,
  ReviewRequest,
  Section,
  Turn,
} from "./types";

type Screen =
  "home" | "start" | "review" | "findings" | "doctor" | "setup" | "settings";

export function NoToken() {
  return (
    <main className="no-token">
      <p className="brand">
        <Mark /> Open Trestle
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
  const [shown, setShown] = useState<Shown | null>(null);
  const [target, setTarget] = useState<Target | null>(null);
  const [searching, setSearching] = useState(false);
  const changeRef = useRef("");
  changeRef.current = splitChange(home?.change ?? "")[0];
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
        setHomeError(errorText(error));
      }
    });
  }, [fail]);

  const loadDoctor = useCallback(
    (last = false) => {
      setChecking(true);
      setDoctorError("");
      getDoctor(last)
        .then(setDoctor, (error: unknown) => {
          if (!fail(error)) {
            setDoctorError(errorText(error));
          }
        })
        .finally(() => setChecking(false));
    },
    [fail],
  );

  const talk = useTurns(hasToken, fail, loadHome);
  const showSetup = useCallback(() => setScreen("setup"), []);
  const setup = useSetup(hasToken, fail, showSetup);
  const [setupNotice, setSetupNotice] = useState("");
  const refreshTurns = talk.refresh;

  // showResult makes the review that just ended the one under Reviews.
  const showResult = useCallback((result: Result) => {
    if (result.review) {
      setTarget(null);
      setShown({
        review: result.review,
        recordId: result.record_id ?? "",
        discussions: [],
        when: "Just now",
        title: result.review.branch || changeRef.current,
      });
    }
  }, []);

  const attach = useCallback((id: string, note: string, plan: Plan) => {
    setRun({
      id,
      note,
      plan,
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
    loadDoctor(true);
    currentReview().then(
      (id) => {
        if (id !== "") {
          setRun((existing) =>
            existing
              ? existing
              : {
                  id,
                  note: "",
                  plan: {},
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
  }, [hasToken, loadHome, loadDoctor, fail]);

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
              // Findings being read stay.
              if (screenRef.current !== "findings") {
                showResult(result);
              }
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
                      problem:
                        "trestle ui no longer has this review, for example because it restarted.",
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
  }, [runId, fail, loadHome, showResult]);

  // A screen that moved the focus into itself keeps it.
  useEffect(() => {
    if (!mainRef.current?.contains(document.activeElement)) {
      mainRef.current?.focus({ preventScroll: true });
    }
    window.scrollTo?.(0, 0);
  }, [screen]);

  // Escape goes back from starting a review.
  useEffect(() => {
    if (screen !== "start") {
      return undefined;
    }
    const onKey = (event: KeyboardEvent) => {
      const target = event.target;
      if (
        event.key === "Escape" &&
        !(
          target instanceof HTMLElement &&
          ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName)
        )
      ) {
        setScreen("home");
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [screen]);

  // A repository without a setup shows the setup on a page of its own, which
  // starts a session when no session was open. It starts once: a canceled
  // one is started again with the button.
  const firstSetup = home !== null && !home.ready;
  const started = useRef(false);
  const { first, state: setupState, open: openSession } = setup;
  useEffect(() => {
    if (firstSetup && first === "none" && setupState === null) {
      if (!started.current) {
        started.current = true;
        void openSession();
      }
    }
  }, [firstSetup, first, setupState, openSession]);

  // Ctrl-K (Cmd-K on a Mac), and / outside a text field, open the search.
  useEffect(() => {
    if (unauthorized || firstSetup) {
      return undefined;
    }
    const onKey = (event: KeyboardEvent) => {
      const slash =
        event.key === "/" &&
        !event.altKey &&
        !event.ctrlKey &&
        !event.metaKey &&
        !typing(event.target);
      if (slash || isSearchKey(event)) {
        event.preventDefault();
        setSearching(true);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [unauthorized, firstSetup]);

  const go = (next: Screen) => {
    setSetupNotice("");
    if (next === "doctor") {
      loadDoctor();
    }
    if (next === "home" || next === "settings") {
      loadHome();
    }
    if (next === "start") {
      setStartProblem("");
      setConflict(false);
    }
    setScreen(next);
  };

  // openSetup shows the setup in progress, or starts one.
  const openSetup = () => {
    go("setup");
    if (setup.state === null) {
      void setup.open();
    }
  };

  const closeSetup = async () => {
    if (await setup.close()) {
      go("home");
    }
  };

  const finishSetup = async () => {
    await setup.close();
    go("home");
    loadDoctor(false);
    setSetupNotice("This repository is set up and ready to review.");
  };

  const start = (request: ReviewRequest) => {
    setStarting(true);
    setStartProblem("");
    setConflict(false);
    startReview(request)
      .then(
        (id) => {
          attach(id, request.note ?? "", {
            checks: request.checks === "run",
            modelChecks: request.model_checks,
          });
          setScreen("review");
        },
        (error: unknown) => {
          if (fail(error)) {
            return;
          }
          setConflict(error instanceof ApiError && error.status === 409);
          setStartProblem(errorText(error));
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
          attach(id, "", {});
        }
        setScreen("review");
      },
      (error: unknown) => {
        if (!fail(error)) {
          setStartProblem(errorText(error));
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
    refreshTurns();
    setTarget(null);
    setShown({
      review: record.review,
      recordId: record.id,
      discussions: record.discussions ?? [],
      when: recordedWhen(record.recorded_at),
      title: record.review.branch ?? "",
    });
    setScreen("findings");
  };

  // openTurn shows the discussion a message belongs to.
  const openTurn = (turn: Turn) => {
    const { record_id: id, finding } = turn.request;
    if (shown?.recordId !== id) {
      const record = home?.history.find((item) => item.id === id);
      if (!record) {
        return;
      }
      openRecord(record);
    }
    setTarget({ finding, chat: true });
    setScreen("findings");
  };

  const openFound = (record: HistoryRecord, finding?: string) => {
    openRecord(record);
    if (finding !== undefined) {
      setTarget({ finding, chat: false });
    }
    mainRef.current?.focus({ preventScroll: true });
  };

  const openFindings = () => {
    refreshTurns();
    setScreen("findings");
  };

  // Reviews shows the newest review until another one is opened.
  const newest = home?.history[0];
  useEffect(() => {
    if (screen === "findings" && !shown && newest) {
      openRecord(newest);
    }
  });

  if (unauthorized) {
    return <NoToken />;
  }

  // The page of the first setup waits for its session to open.
  const opening =
    firstSetup &&
    (first === "reading" ||
      setup.working === "open" ||
      (first === "none" && !started.current));
  const setupBody =
    setup.state !== null || opening ? (
      <SetupFlow
        control={setup}
        onClose={() => void closeSetup()}
        onDone={() => void finishSetup()}
      />
    ) : (
      <SetupScreen home={home} control={setup} onOpen={openSetup} />
    );

  // Nothing but the setup works yet, so the page has no sidebar.
  if (firstSetup) {
    return (
      <div className="app app-alone">
        <a className="skip-link" href="#main">
          Skip to content
        </a>
        <header className="topbar">
          <p className="brand">
            <Mark /> Open Trestle
          </p>
          <p className="sidebar-repo">{home?.title}</p>
        </header>
        <main id="main" ref={mainRef} tabIndex={-1} className="main">
          {setupBody}
        </main>
      </div>
    );
  }

  const running = run !== null && !run.done;
  const change = changeRef.current;
  const nav: {
    screen: Screen;
    label: string;
    icon: ReactNode;
    action: () => void;
  }[] = [
    {
      screen: "home",
      label: "Home",
      icon: <HomeIcon />,
      action: () => go("home"),
    },
    {
      screen: "findings",
      label: "Reviews",
      icon: <ReviewsIcon />,
      action: openFindings,
    },
    {
      screen: "setup",
      label: "Setup",
      icon: <SetupIcon />,
      action: () => go("setup"),
    },
    {
      screen: "doctor",
      label: "Doctor",
      icon: <DoctorIcon />,
      action: () => go("doctor"),
    },
    {
      screen: "settings",
      label: "Settings",
      icon: <SettingsIcon />,
      action: () => go("settings"),
    },
  ];

  const commands: SearchCommand[] = nav.map((item) => ({
    label: item.label,
    icon: item.icon,
    run: item.action,
  }));
  if (running) {
    commands.unshift({
      label: "Watch the review",
      icon: <RunningIcon />,
      run: () => setScreen("review"),
    });
  } else if (home?.ready) {
    commands.unshift({
      label: "Review this branch",
      icon: <PlayIcon />,
      run: () => go("start"),
    });
  }

  let reviewRow = null;
  if (run) {
    const end = endOf(run);
    const progress = readEvents(run.events, run.plan, end);
    const result = run.result?.review ? verdict(run.result.review).word : "";
    reviewRow = (
      <button
        type="button"
        key="review"
        className={running ? "live-row is-running" : "live-row"}
        aria-current={screen === "review" ? "page" : undefined}
        onClick={() => setScreen("review")}
      >
        <ProgressRing
          value={progress.passed / Math.max(progress.steps.length, 1)}
          running={running}
        />
        <span className="live-text">
          <span className="live-title">
            {running ? "Review running" : "Latest review"}
          </span>
          <span className="live-detail">
            {running
              ? `${progress.passed} of ${progress.steps.length} steps`
              : result || "Did not run"}
          </span>
        </span>
      </button>
    );
  }

  // The message being answered, or an answer not looked at yet.
  const { latest } = talk;
  let turnRow = null;
  if (latest && (!latest.result || latest.id !== talk.seen)) {
    const about = [
      ...(home?.history ?? []).map((record) => record.review),
      ...(shown ? [shown.review] : []),
    ]
      .flatMap((review) => review.findings)
      .find((finding) => finding.identity === latest.request.finding);
    let icon = <RunningIcon />;
    let words = "Checker answering";
    if (latest.result?.turn) {
      icon = <CheckIcon />;
      words = "Checker answered";
    } else if (latest.result) {
      icon = <AlertIcon />;
      words = "No answer";
    }
    turnRow = (
      <button
        type="button"
        key="turn"
        className="live-row"
        onClick={() => openTurn(latest)}
      >
        {icon}
        <span className="live-text">
          <span className="live-title">{words}</span>
          <span className="live-detail">{about && location(about)}</span>
        </span>
      </button>
    );
  }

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
        <div className="page">
          <Skeleton label="Loading" lines={3} />
        </div>
      );
      break;
    case "review":
      body = run ? (
        <ReviewProgress
          run={run}
          change={change}
          onHome={() => go("home")}
          onStop={stop}
          onFindings={() => {
            if (run.result) {
              showResult(run.result);
            }
            setScreen("findings");
          }}
        />
      ) : (
        <div className="page">
          <p className="muted">No review is running.</p>
        </div>
      );
      break;
    case "findings":
      body =
        !shown && (newest || (!home && homeError === "")) ? (
          <div className="page">
            <h1 className="title">Reviews</h1>
            <Skeleton label="Loading the reviews" lines={3} />
          </div>
        ) : (
          <Findings
            shown={shown}
            target={target}
            home={home}
            talk={talk}
            onOpenTurn={openTurn}
            onHome={() => go("home")}
            onUnauthorized={onUnauthorized}
            onIgnored={loadHome}
          />
        );
      break;
    case "doctor":
      body = (
        <Doctor
          sections={doctor}
          error={doctorError}
          checking={checking}
          onRun={() => loadDoctor()}
        />
      );
      break;
    case "setup":
      body = setupBody;
      break;
    case "settings":
      body = (
        <Settings
          home={home}
          onChanged={loadHome}
          onUnauthorized={onUnauthorized}
        />
      );
      break;
    default:
      body = (
        <HomeScreen
          home={home}
          error={homeError}
          running={running}
          settingUp={setup.state !== null}
          notice={setupNotice}
          doctor={doctorError === "" ? doctor : null}
          checking={checking}
          onRetry={loadHome}
          onStart={() => go("start")}
          onWatch={() => setScreen("review")}
          onOpen={openRecord}
          onDoctor={() => go("doctor")}
          onChangeSetup={openSetup}
        />
      );
  }

  return (
    <div className="app">
      <a
        className="skip-link"
        href="#main"
        onClick={(event) => {
          // The address stays as it is: a fragment in it would be read as
          // the key when the page loads again.
          event.preventDefault();
          mainRef.current?.focus();
        }}
      >
        Skip to content
      </a>
      <header className="sidebar">
        <div className="sidebar-head">
          <p className="brand">
            <Mark /> Open Trestle
          </p>
          {home && <p className="sidebar-repo">{home.title}</p>}
        </div>
        <button
          type="button"
          className="search-button"
          aria-label="Search reviews, findings and commands"
          aria-haspopup="dialog"
          aria-keyshortcuts={
            modifierName() === "Cmd" ? "Meta+K /" : "Control+K /"
          }
          onClick={() => setSearching(true)}
        >
          <SearchIcon />
          <span className="search-label">Search</span>
          <kbd>{modifierName()} K</kbd>
        </button>
        {running ? [reviewRow, turnRow] : [turnRow, reviewRow]}
        <nav aria-label="Main" className="nav">
          <ul>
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
                  {item.icon}
                  <span>{item.label}</span>
                </button>
              </li>
            ))}
          </ul>
        </nav>
      </header>
      <main
        id="main"
        ref={mainRef}
        tabIndex={-1}
        className={screen === "findings" && shown ? "main main-wide" : "main"}
      >
        {body}
      </main>
      {searching && (
        <SearchDialog
          commands={commands}
          history={home?.history ?? null}
          error={homeError !== ""}
          onOpen={openFound}
          onClose={() => setSearching(false)}
        />
      )}
    </div>
  );
}
