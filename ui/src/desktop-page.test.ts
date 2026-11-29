// Tests the desktop app's own page, which has no build of its own.
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import html from "../../desktop/ui/index.html?raw";
import script from "../../desktop/ui/main.js?raw";

const entry = (name: string) => ({
  path: `/src/${name}`,
  name,
  place: `~/${name}`,
});
const problem = {
  title: "trestle ui stopped",
  detail: "<b>why</b>",
  next: "",
  command: "",
};

let entries = [entry("ledger"), entry("<i>hostile</i>")];
const invoke = vi.fn<(command: string, args?: object) => Promise<unknown>>();

// Loads the page, with an answer for each command the test replaces.
async function open(answers: Record<string, () => Promise<unknown>> = {}) {
  invoke.mockImplementation(async (command) =>
    command in answers
      ? answers[command]!()
      : { recent: entries, visit: 3, notice: null },
  );
  const page = new DOMParser().parseFromString(html, "text/html");
  document.body.replaceChildren(...page.body.childNodes);
  new Function(script)();
  await waitFor(() => expect(invoke).toHaveBeenCalled());
}

beforeEach(() => {
  entries = [entry("ledger"), entry("<i>hostile</i>")];
  invoke.mockReset();
  vi.stubGlobal("__TAURI_INTERNALS__", { invoke });
});

const row = (name: string) =>
  screen.findByRole("button", { name: `${name} ~/${name}` });

it("shows names as text and moves between them with the arrow keys", async () => {
  await open();
  const first = await row("ledger");
  first.focus();
  fireEvent.keyDown(first, { key: "ArrowDown" });
  expect(await row("<i>hostile</i>")).toHaveFocus();
  expect(document.querySelector(".recent i")).toBeNull();
});

it("opens one repository at a time", async () => {
  await open({ open_recent: () => new Promise(() => undefined) });
  fireEvent.click(await row("ledger"));
  const other = await row("<i>hostile</i>");
  expect(other).toHaveAttribute("aria-disabled", "true");
  fireEvent.click(other);
  const opened = invoke.mock.calls.filter(([name]) => name === "open_recent");
  expect(opened).toEqual([["open_recent", { path: "/src/ledger", visit: 3 }]]);
});

it("shows a failed open and puts the focus back on its row", async () => {
  await open({ open_recent: () => Promise.reject(problem) });
  fireEvent.click(await row("ledger"));
  expect(await screen.findByRole("alert")).toHaveTextContent("<b>why</b>");
  await waitFor(async () => expect(await row("ledger")).toHaveFocus());
  expect(await row("ledger")).not.toHaveAttribute("aria-disabled");
});

it("shows a failed open when the list cannot be read again", async () => {
  let broken = false;
  await open({
    list_recent: async () => {
      if (broken) throw "no list";
      return { recent: entries, visit: 3, notice: null };
    },
    open_recent: () => Promise.reject(problem),
  });
  const first = await row("ledger");
  broken = true;
  fireEvent.click(first);
  expect(await screen.findByRole("alert")).toHaveTextContent(problem.title);
  await waitFor(() => expect(first).not.toHaveAttribute("aria-disabled"));
});

it("removes a repository and focuses the next one", async () => {
  await open();
  const first = await row("ledger");
  entries = entries.slice(1);
  fireEvent.keyDown(first, { key: "Delete" });
  await waitFor(async () => expect(await row("<i>hostile</i>")).toHaveFocus());
  expect(invoke).toHaveBeenLastCalledWith("list_recent", {
    forget: "/src/ledger",
  });
});

it("says why a repository could not be removed", async () => {
  let broken = false;
  await open({
    list_recent: async () => {
      if (broken) throw "no list";
      return { recent: entries, visit: 3, notice: null };
    },
  });
  const first = await row("ledger");
  broken = true;
  fireEvent.keyDown(first, { key: "Delete" });
  expect(await screen.findByRole("alert")).toHaveTextContent("no list");
});

it("shows what the app noted", async () => {
  await open({
    list_recent: async () => ({ recent: [], visit: 3, notice: problem }),
  });
  expect(await screen.findByRole("alert")).toHaveTextContent(problem.title);
});
