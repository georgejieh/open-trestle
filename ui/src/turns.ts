import { useCallback, useEffect, useRef, useState } from "react";
import {
  ApiError,
  cancelTurn,
  errorText,
  isAbort,
  listTurns,
  readTurn,
  retryDelay,
  sendTurn,
  wait,
} from "./api";
import type {
  Discussion,
  DiscussionRequest,
  DiscussionTurn,
  Turn,
} from "./types";

// maxMessageBytes is the longest message a discussion accepts.
export const maxMessageBytes = 2048;

// messageBytes is the size of a message as it is sent.
export function messageBytes(message: string): number {
  return new TextEncoder().encode(message.trim()).length;
}

// ChatTurn is an answered message; kept is false when it is not in the
// review history.
export interface ChatTurn extends DiscussionTurn {
  kept: boolean;
}

// Chat is the discussion of one finding: the answered messages, how the last
// message of this session ended, and the one being answered.
export interface Chat {
  turns: ChatTurn[];
  withdrawn: boolean;
  problem: string;
  hint: string;
  notices: string[];
  // answered is set when the last message got an answer.
  answered: boolean;
  pending?: Turn;
}

function about(turn: Turn, record: string, finding: string): boolean {
  return turn.request.record_id === record && turn.request.finding === finding;
}

// chatOf is the discussion of a finding of a saved review, from what was
// kept with the review and the messages of this session. Discussions only
// grow, so the longest one is the newest.
export function chatOf(
  record: string,
  finding: string,
  kept: Discussion[][],
  session: Turn[],
): Chat {
  const own = session.filter((turn) => about(turn, record, finding));
  const newest = [
    ...kept.flat().filter((discussion) => discussion.finding === finding),
    ...own.flatMap((turn) => turn.result?.discussion ?? []),
  ].reduce<Discussion | undefined>(
    (best, item) =>
      best && best.turns.length >= item.turns.length ? best : item,
    undefined,
  );
  const turns = [
    ...(newest?.turns ?? []).map((turn) => ({ ...turn, kept: true })),
    ...own.flatMap((turn) =>
      turn.result?.turn && !turn.result.discussion
        ? [{ ...turn.result.turn, kept: false }]
        : [],
    ),
  ].sort((one, two) => Date.parse(one.at) - Date.parse(two.at));
  const last = own[own.length - 1];
  const chat: Chat = {
    turns,
    withdrawn: newest?.withdrawn ?? false,
    problem: "",
    hint: "",
    notices: [],
    answered: false,
  };
  if (!last) {
    return chat;
  }
  if (!last.result) {
    return { ...chat, pending: last };
  }
  const { problem, hint, notices, turn, discussion } = last.result;
  let reason = problem ?? "";
  if (reason === "" && !turn) {
    reason = "The checker gave no answer.";
  } else if (reason === "" && !discussion) {
    reason =
      "The answer could not be saved in the review history. Its cost still counts toward spending.";
  }
  return {
    ...chat,
    problem: reason,
    hint: hint ?? "",
    notices: notices ?? [],
    answered: turn !== undefined,
  };
}

// Talk is the messages of this session and the drafts of the next ones, for
// every finding.
export interface Talk {
  turns: Turn[];
  latest: Turn | undefined;
  // seen is the latest ended message whose end was shown.
  seen: string;
  // lost is set while trestle ui cannot be reached.
  lost: boolean;
  sending: boolean;
  // failure says why a message could not be sent, for the finding it is about.
  failure: { key: string; text: string };
  drafts: Record<string, string>;
  setDraft: (key: string, text: string) => void;
  send: (request: DiscussionRequest) => void;
  stop: (id: string) => void;
  see: (id: string) => void;
  refresh: () => void;
}

export function chatKey(record: string, finding: string): string {
  return `${record}:${finding}`;
}

// useTurns follows the messages of this session: it reads them when the page
// loads, waits for the one being answered, and puts a message that got no
// answer back in its draft. onEnded runs when a message has ended.
export function useTurns(
  enabled: boolean,
  fail: (error: unknown) => boolean,
  onEnded: () => void,
): Talk {
  const [turns, setTurns] = useState<Turn[]>([]);
  const [seen, setSeen] = useState("");
  const [lost, setLost] = useState(false);
  const [sending, setSending] = useState(false);
  const [failure, setFailure] = useState({ key: "", text: "" });
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const known = useRef(new Set<string>());

  const setDraft = useCallback(
    (key: string, text: string) =>
      setDrafts((all) => ({ ...all, [key]: text })),
    [],
  );

  // restore puts a message without an answer back in its box.
  const restore = useCallback((turn: Turn) => {
    if (turn.result && !turn.result.turn) {
      const key = chatKey(turn.request.record_id, turn.request.finding);
      setDrafts((all) =>
        all[key] ? all : { ...all, [key]: turn.request.message },
      );
    }
  }, []);

  const loaded = useRef(false);
  const refresh = useCallback(() => {
    listTurns().then(
      (list) => {
        const fresh = list.filter((turn) => !known.current.has(turn.id));
        for (const [index, turn] of fresh.entries()) {
          known.current.add(turn.id);
          const { record_id: record, finding } = turn.request;
          if (
            !fresh.slice(index + 1).some((item) => about(item, record, finding))
          ) {
            restore(turn);
          }
        }
        setTurns((all) => {
          const added = fresh.filter(
            (turn) => !all.some((item) => item.id === turn.id),
          );
          return added.length === 0 ? all : [...all, ...added];
        });
        // What had ended when the page loaded is not news.
        const last = list[list.length - 1];
        if (!loaded.current && last?.result) {
          setSeen(last.id);
        }
        loaded.current = true;
      },
      (error: unknown) => {
        fail(error);
      },
    );
  }, [fail, restore]);

  useEffect(() => {
    if (enabled) {
      refresh();
    }
  }, [enabled, refresh]);

  const running = turns.find((turn) => !turn.result)?.id ?? "";
  useEffect(() => {
    if (running === "") {
      return undefined;
    }
    const controller = new AbortController();
    const signal = controller.signal;
    const update = (next: Turn) =>
      setTurns((all) => all.map((turn) => (turn.id === next.id ? next : turn)));
    (async () => {
      while (!signal.aborted) {
        try {
          const turn = await readTurn(running, signal);
          if (signal.aborted) {
            return;
          }
          setLost(false);
          update(turn);
          if (turn.result) {
            restore(turn);
            onEnded();
            return;
          }
        } catch (error) {
          if (isAbort(error) || signal.aborted || fail(error)) {
            return;
          }
          if (error instanceof ApiError && error.status === 404) {
            setLost(false);
            setTurns((all) =>
              all.map((turn) =>
                turn.id === running
                  ? {
                      ...turn,
                      result: {
                        code: 1,
                        problem: "trestle ui no longer knows this message.",
                      },
                    }
                  : turn,
              ),
            );
            return;
          }
          setLost(true);
          await wait(retryDelay, signal);
        }
      }
    })();
    return () => controller.abort();
  }, [running, fail, restore, onEnded]);

  const send = useCallback(
    (request: DiscussionRequest) => {
      const key = chatKey(request.record_id, request.finding);
      setSending(true);
      setFailure({ key: "", text: "" });
      sendTurn(request)
        .then(
          (turn) => {
            known.current.add(turn.id);
            setTurns((all) => [...all, turn]);
            setDraft(key, "");
          },
          (error: unknown) => {
            if (fail(error)) {
              return;
            }
            setFailure({ key, text: errorText(error) });
            if (error instanceof ApiError && error.status === 409) {
              refresh();
            }
          },
        )
        .finally(() => setSending(false));
    },
    [fail, refresh, setDraft],
  );

  const stop = useCallback(
    (id: string) => {
      const mark = (stopping: boolean) =>
        setTurns((all) =>
          all.map((turn) =>
            turn.id === id && !turn.result ? { ...turn, stopping } : turn,
          ),
        );
      mark(true);
      cancelTurn(id).catch((error: unknown) => {
        fail(error);
        mark(false);
      });
    },
    [fail],
  );

  return {
    turns,
    latest: turns[turns.length - 1],
    seen,
    lost,
    sending,
    failure,
    drafts,
    setDraft,
    send,
    stop,
    see: setSeen,
    refresh,
  };
}
