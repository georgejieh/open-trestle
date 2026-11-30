import { useCallback, useEffect, useRef, useState } from "react";
import {
  ApiError,
  cancelSetup,
  errorText,
  getSetup,
  openSetup,
  sendSetup,
  wait,
  type SetupAction,
} from "./api";
import type { SetupState } from "./types";

// pollDelay is how long the page waits before it asks again about a request
// that another page, or this one before a reload, sent.
const pollDelay = 1000;

export interface SetupControl {
  state: SetupState | null;
  // first is what the first read found: a session, none (also when the read
  // failed), or nothing yet while it is under way.
  first: "reading" | "none" | "found";
  // working names the request on its way, and is empty without one.
  working: string;
  error: string;
  open: () => Promise<SetupState | null>;
  // send resolves to the new state, or null when the request failed.
  send: (action: SetupAction) => Promise<SetupState | null>;
  // close cancels the setup and reports whether it is gone.
  close: () => Promise<boolean>;
}

// useSetup holds the setup session of the server. Requests go one at a time,
// each for the session it was made in and the state the one before it left;
// one whose session has ended is not sent. Cancel goes at once, and drops
// those before it and every read under way. onFound is told of a session that
// was open when the page loaded.
export function useSetup(
  enabled: boolean,
  fail: (error: unknown) => boolean,
  onFound: () => void,
): SetupControl {
  const [state, setState] = useState<SetupState | null>(null);
  const [working, setWorking] = useState("");
  const [error, setError] = useState("");
  const [first, setFirst] = useState<SetupControl["first"]>("reading");
  const latest = useRef<SetupState | null>(null);
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  // Requests are numbered as they are sent, so that an answer is not shown
  // after the answer to a later one. canceled counts the sessions canceled.
  const sent = useRef(0);
  const shown = useRef(0);
  const canceled = useRef(0);
  const found = useRef(onFound);
  found.current = onFound;

  // show shows the answer to a request, and reports whether it is the newest.
  const show = useCallback((number: number, next: SetupState | null) => {
    const now = latest.current;
    const older =
      next?.session === now?.session &&
      (next?.revision ?? 0) < (now?.revision ?? 0);
    if (number < shown.current || older) {
      return false;
    }
    shown.current = number;
    latest.current = next;
    setState(next);
    return true;
  }, []);

  const read = useCallback(async () => {
    const before = canceled.current;
    const number = ++sent.current;
    const next = await getSetup();
    return canceled.current === before && show(number, next) ? next : null;
  }, [show]);

  const run = useCallback(
    (name: string, work: () => Promise<SetupState | null>) => {
      const before = canceled.current;
      const session = latest.current?.session;
      const current = () => canceled.current === before;
      const next = queue.current.then(async () => {
        if (!current() || latest.current?.session !== session) {
          return null;
        }
        setWorking(name);
        setError("");
        const number = ++sent.current;
        try {
          const answer = await work();
          return current() && show(number, answer) ? answer : null;
        } catch (problem) {
          if (current() && !fail(problem)) {
            setError(errorText(problem));
            // The session may have changed or ended elsewhere.
            if (problem instanceof ApiError && problem.status === 409) {
              await read().catch(() => null);
            }
          }
          return null;
        } finally {
          if (current()) {
            setWorking("");
          }
        }
      });
      queue.current = next;
      return next;
    },
    [fail, read, show],
  );

  const open = useCallback(() => run("open", openSetup), [run]);
  const send = useCallback(
    (action: SetupAction) =>
      run(action.action, () => {
        // The session is the one the request was made in.
        const { session, revision } = latest.current ?? {
          session: "",
          revision: 0,
        };
        return sendSetup(session, revision, action);
      }),
    [run],
  );
  const close = useCallback(async () => {
    const session = latest.current?.session;
    if (session === undefined) {
      return true;
    }
    try {
      await cancelSetup(session);
    } catch (problem) {
      if (fail(problem)) {
        return false;
      }
      if (problem instanceof ApiError && problem.status === 409) {
        await read().catch(() => null);
      }
      // One that has ended already needs no canceling.
      if (latest.current === null) {
        return true;
      }
      setError(errorText(problem));
      return false;
    }
    canceled.current++;
    queue.current = Promise.resolve();
    shown.current = sent.current;
    latest.current = null;
    setState(null);
    setWorking("");
    setError("");
    return true;
  }, [fail, read]);

  useEffect(() => {
    if (!enabled) {
      return;
    }
    read().then(
      (current) => {
        setFirst(current ? "found" : "none");
        if (current) {
          found.current();
        }
      },
      () => setFirst("none"),
    );
  }, [enabled, read]);

  // A request sent before a reload is still at work. Reads go one at a time.
  const busy = state?.busy === true && working === "";
  useEffect(() => {
    if (!busy) {
      return undefined;
    }
    const controller = new AbortController();
    (async () => {
      while (!controller.signal.aborted) {
        await wait(pollDelay, controller.signal);
        if (!controller.signal.aborted) {
          await read().catch(() => null);
        }
      }
    })();
    return () => controller.abort();
  }, [busy, read]);

  return { state, first, working, error, open, send, close };
}
