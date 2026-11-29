import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { SearchDialog, type SearchCommand } from "./Search";
import { findFindings, findReviews, matches } from "./matching";
import type { HistoryRecord } from "./types";

function record(id: string, branch: string, at: string): HistoryRecord {
  return {
    id,
    recorded_at: at,
    review: {
      status: "findings",
      ci: "blocked",
      finished: true,
      base: "9f8e7d6c".repeat(5),
      head: `${id}2b3c4d5`.padEnd(40, "0"),
      branch,
      findings: [
        {
          rank: 1,
          identity: `${id}-f1`,
          severity: "high",
          title: `Rounding in ${branch} <img src=x onerror=alert(1)>`,
          claim: "",
          path: "ledger/round.go",
          side: "head",
          start_line: 5,
          end_line: 6,
          blocking: true,
        },
      ],
      cost_micro_usd: 0,
      cost_known: false,
    },
  };
}

const history = [
  record("a", "fix/rounding", "2026-03-04T10:00:00"),
  record("b", "feat/export", "2026-01-05T10:00:00"),
];

describe("matching", () => {
  it("needs every word, in any case and order", () => {
    expect(matches("Review this branch", "BRANCH rev")).toBe(true);
    expect(matches("Review this branch", "branch doctor")).toBe(false);
    expect(matches("Review this branch", "")).toBe(true);
  });

  it("finds reviews by branch, commit, time and result", () => {
    const ids = (query: string) =>
      findReviews(history, query).map((found) => found.id);
    expect(ids("export")).toEqual(["b"]);
    expect(ids("a2b3c4d")).toEqual(["a"]);
    expect(ids("9f8e7d6c")).toEqual(["a", "b"]);
    expect(ids("march 4")).toEqual(["a"]);
    expect(ids("Jan")).toEqual(["b"]);
    expect(ids("blocked rounding")).toEqual(["a"]);
    expect(ids("(")).toEqual([]);
  });

  it("finds findings by title and path", () => {
    const ids = (query: string) =>
      findFindings(history, query).map(({ finding }) => finding.identity);
    expect(ids("round.go:5")).toEqual(["a-f1", "b-f1"]);
    expect(ids("rounding export")).toEqual(["b-f1"]);
    expect(ids("nothing")).toEqual([]);
  });
});

describe("dialog", () => {
  const ran = vi.fn();
  const onOpen = vi.fn();
  const onClose = vi.fn();
  const commands: SearchCommand[] = ["Home", "Reviews", "Doctor"].map(
    (label) => ({ label, icon: null, run: () => ran(label) }),
  );
  const open = (
    props: Partial<Parameters<typeof SearchDialog>[0]> = {},
  ): HTMLElement => {
    render(
      <SearchDialog
        commands={commands}
        history={history}
        error={false}
        onOpen={onOpen}
        onClose={onClose}
        {...props}
      />,
    );
    return screen.getByRole("combobox");
  };
  const type = (input: HTMLElement, value: string) =>
    fireEvent.change(input, { target: { value } });
  const selected = () => screen.getByRole("option", { selected: true });

  beforeEach(() => vi.clearAllMocks());

  it("is a combobox of grouped options", () => {
    const input = open();
    expect(input).toHaveFocus();
    expect(input).toHaveAccessibleName("Search reviews, findings and commands");
    expect(input).toHaveAttribute("aria-expanded", "true");
    const list = screen.getByRole("listbox", { name: "Results" });
    expect(input).toHaveAttribute("aria-controls", list.id);
    expect(
      within(list)
        .getAllByRole("group")
        .map((group) => group.getAttribute("aria-labelledby"))
        .map((id) => document.getElementById(id ?? "")?.textContent),
    ).toEqual(["Commands", "Recent reviews"]);
    expect(input).toHaveAttribute("aria-activedescendant", selected().id);
    type(input, "round.go");
    expect(screen.getByRole("group", { name: "Findings" })).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("2 results");
  });

  it("moves with the arrow keys, around the ends, and opens with Enter", () => {
    const input = open();
    expect(selected()).toHaveTextContent("Home");
    fireEvent.keyDown(input, { key: "ArrowUp" });
    expect(selected()).toHaveTextContent("feat/export");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(ran).toHaveBeenCalledExactlyOnceWith("Reviews");
    expect(onClose).toHaveBeenCalled();
  });

  it("starts again at the top when the query changes", () => {
    const input = open();
    fireEvent.keyDown(input, { key: "ArrowUp" });
    type(input, "o");
    expect(selected()).toHaveTextContent("Home");
  });

  it("opens a review with Enter", () => {
    const input = open();
    type(input, "export blocked");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onOpen).toHaveBeenLastCalledWith(history[1]);
  });

  it("opens a finding with a click", () => {
    type(open(), "round.go fix");
    fireEvent.click(screen.getByRole("option"));
    expect(onOpen).toHaveBeenLastCalledWith(history[0], "a-f1");
  });

  it("shows text as text", () => {
    const input = open();
    type(input, "onerror");
    expect(document.querySelector("img")).toBeNull();
    type(input, "<b>none</b>");
    expect(
      screen.getAllByText("Nothing matches “<b>none</b>”.")[0],
    ).toBeVisible();
    expect(input).toHaveAttribute("aria-expanded", "false");
    expect(input).not.toHaveAttribute("aria-controls");
    expect(input).not.toHaveAttribute("aria-activedescendant");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onClose).not.toHaveBeenCalled();
  });

  it("bounds the results and says how many there are", () => {
    const many = Array.from({ length: 30 }, (_, index) =>
      record(`r${index}`, "main", "2026-03-04T10:00:00"),
    );
    const input = open({ history: many });
    type(input, "round.go");
    expect(screen.getAllByRole("option")).toHaveLength(20);
    expect(screen.getByText("Findings, first 20 of 30")).toBeInTheDocument();
  });

  it("offers the commands while the reviews are not there", () => {
    open({ history: null });
    expect(screen.getAllByRole("option")).toHaveLength(3);
    expect(screen.getAllByText("Reading the reviews…")).toHaveLength(2);
  });

  it("says when the reviews cannot be read", () => {
    open({ history: null, error: true });
    expect(screen.getAllByText("The reviews cannot be read.")).toHaveLength(2);
  });

  it("closes with the button, the shortcut, a click beside it and Escape", () => {
    const input = open();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    fireEvent.keyDown(input, { key: "k", ctrlKey: true });
    fireEvent.click(screen.getByRole("dialog"));
    // Escape cancels a modal dialog.
    fireEvent(
      screen.getByRole("dialog"),
      new Event("cancel", { cancelable: true }),
    );
    expect(onClose).toHaveBeenCalledTimes(4);
  });
});
