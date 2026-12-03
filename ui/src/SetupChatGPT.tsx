import { useEffect, useId } from "react";
import type { SetupAction } from "./api";
import { sentence } from "./format";
import { AlertIcon, CheckIcon } from "./Icons";
import { Command } from "./parts";
import { FieldError } from "./SetupFields";
import type { SetupChatGPT } from "./types";

// pollDelay is how long the page waits before it asks again how a sign-in
// under way stands.
const pollDelay = 1500;

// The only addresses the page shows: the one-time address on this machine
// that leads to OpenAI's sign-in page, and ChatGPT's usage page.
const openAddress = /^http:\/\/127\.0\.0\.1:\d{1,5}\/sign-in\/[0-9a-f]{32}$/;
const usagePage = /^https:\/\/chatgpt\.com\/[a-z/]*$/;

const planNote =
  ": reviews count against the ChatGPT plan of the account you sign in with, not an API key.";
const pendingNote =
  "Sign in with ChatGPT in your browser, and allow Open Trestle to use your ChatGPT plan. This page goes on when you are done.";

// ChatGPTSignIn is the ChatGPT account of a setup on a ChatGPT plan.
// Continue with ChatGPT has trestle ui open OpenAI's sign-in page in the
// browser; the page then asks how the sign-in stands until it has ended.
// Accounts are named by their tag. With others, it offers the other accounts
// saved on this machine.
export function ChatGPTSignIn({
  chat,
  revision,
  working,
  problem,
  others,
  send,
}: {
  chat: SetupChatGPT;
  // revision changes with each answer, so a pending sign-in is asked about
  // again after the last answer.
  revision: number;
  working: string;
  // problem is why the step cannot go on.
  problem: string;
  others: boolean;
  send: (action: SetupAction) => Promise<unknown>;
}) {
  const id = useId();
  const pending = chat.status === "pending";
  const signedIn = chat.status === "signed-in";
  useEffect(() => {
    if (!pending || working !== "") {
      return undefined;
    }
    const timer = window.setTimeout(
      () => void send({ action: "chatgpt/status" }),
      pollDelay,
    );
    return () => window.clearTimeout(timer);
  }, [pending, revision, working, send]);

  const accounts = others && !pending ? (chat.accounts ?? []) : [];
  const start = (tag: string) =>
    void send({ action: "chatgpt/start", value: tag });
  const use = (tag: string) => void send({ action: "chatgpt/use", value: tag });
  return (
    <section className="card setup-key" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className="headline">
        ChatGPT account
      </h2>
      <p>
        <span className="strong">Using ChatGPT plan</span>
        {planNote}
      </p>
      {usagePage.test(chat.usage) && (
        <p className="caption">
          <a
            className="link-button"
            href={chat.usage}
            target="_blank"
            rel="noreferrer"
          >
            Manage usage
          </a>{" "}
          {chat.usage}
        </p>
      )}
      <div role="status">
        {signedIn && (
          <p className="setup-note">
            <CheckIcon className="tone-ok" />
            <span>Signed in to ChatGPT as account {chat.account}.</span>
          </p>
        )}
        {!signedIn && !pending && chat.account && (
          <p>Account {chat.account} needs a new sign-in to use the plan.</p>
        )}
        {pending && <p>{pendingNote}</p>}
        {chat.message &&
          (chat.status === "signed-out" ? (
            <p>{sentence(chat.message)}</p>
          ) : (
            <p className="setup-note tone-medium">
              <AlertIcon />
              <span>{sentence(chat.message)}</span>
            </p>
          ))}
      </div>
      {pending && chat.open && openAddress.test(chat.open) && (
        <>
          <p className="caption">
            If your browser did not open, open this address on this machine:
          </p>
          <Command command={chat.open} />
        </>
      )}
      {accounts.length > 0 && (
        <ul className="options" aria-label="Other ChatGPT accounts">
          {accounts.map((account) => (
            <li key={account.tag} className="option">
              <span className="option-text">Account {account.tag}</span>
              <button
                type="button"
                className="button button-small"
                onClick={() =>
                  account.ready ? use(account.tag) : start(account.tag)
                }
              >
                {account.ready ? "Use" : "Sign in again"}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="actions">
        {pending && (
          <button
            type="button"
            className="button"
            onClick={() => void send({ action: "chatgpt/cancel" })}
          >
            Cancel sign-in
          </button>
        )}
        {signedIn && (
          <button
            type="button"
            className="button"
            aria-busy={working === "chatgpt/sign-out"}
            onClick={() => void send({ action: "chatgpt/sign-out" })}
          >
            Sign out
          </button>
        )}
        {signedIn && others && (
          <button type="button" className="button" onClick={() => start("")}>
            Sign in with another account
          </button>
        )}
        {!signedIn && !pending && (
          <button
            type="button"
            className="button button-primary"
            aria-busy={working === "chatgpt/start"}
            aria-describedby={problem !== "" ? `${id}-problem` : undefined}
            onClick={() => start("")}
          >
            Continue with ChatGPT
          </button>
        )}
      </div>
      {problem !== "" && !signedIn && (
        <FieldError id={`${id}-problem`} text={problem} />
      )}
    </section>
  );
}
