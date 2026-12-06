import { expect, type Locator, type Page } from "@playwright/test";

// The fixture server reads the scenario from the session token: its name in
// hex, padded with zeros to the 64 characters trestle ui uses.
export function tokenFor(scenario: string): string {
  return Array.from(new TextEncoder().encode(scenario), (byte) =>
    byte.toString(16).padStart(2, "0"),
  )
    .join("")
    .padEnd(64, "0");
}

// Every screen opens at this time, so "Today" and running times stay fixed.
export const now = new Date("2026-11-28T12:00:00Z");

export interface Screen {
  scenario: string;
  // expected matches the page errors that the screen is about.
  expected?: RegExp;
  open: (page: Page) => Promise<void>;
}

async function nav(page: Page, name: string) {
  await page.getByRole("button", { name, exact: true }).click();
}

function isWide(page: Page): boolean {
  return (page.viewportSize()?.width ?? 0) >= 1200;
}

// openChat shows the discussion of the first finding: in its own column of a
// wide window, and in place of the finding in a narrow one.
async function openChat(page: Page): Promise<Locator> {
  await nav(page, "Reviews");
  if (!isWide(page)) {
    await page.locator(".finding-item").first().click();
    await page.locator(".chat-open").click();
  }
  const chat = page.getByRole("region", { name: "Discuss this finding" });
  await expect(chat).toBeVisible();
  return chat;
}

// spending opens the home of a scenario and waits for what its spending says.
function spending(scenario: string, words: string): Screen {
  return {
    scenario,
    open: async (page) => {
      const card = page.getByRole("region", { name: /^Spending/ });
      await expect(card.getByText(words).first()).toBeVisible();
      await expect(page.getByText("Doctor found 1 problem.")).toBeVisible();
    },
  };
}

// openSearch opens the search with the keyboard and types the query.
async function openSearch(page: Page, query: string): Promise<Locator> {
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await page.keyboard.press("Control+k");
  const dialog = page.getByRole("dialog", { name: "Search" });
  const input = dialog.getByRole("combobox");
  await expect(input).toBeFocused();
  await input.fill(query);
  return dialog;
}

// setup opens a setup in progress and waits for what it says.
function setup(
  scenario: string,
  words: string | RegExp,
  act?: (page: Page) => Promise<void>,
): Screen {
  return {
    scenario,
    open: async (page) => {
      await act?.(page);
      await expect(page.getByText(words).first()).toBeVisible();
    },
  };
}

async function press(page: Page, name: string) {
  await page.getByRole("button", { name, exact: true }).click();
}

const waiting = "You can write again once the checker answers.";

export const screens: Record<string, Screen> = {
  home: {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("Doctor found 1 problem.")).toBeVisible();
    },
  },
  "home-first": {
    scenario: "first",
    open: async (page) => {
      await expect(page.getByText(/Your first review takes/)).toBeVisible();
    },
  },
  "spending-none": spending("no-spending", "No limit set"),
  "spending-no-limit": spending("no-limit", "1 review is counted at"),
  "spending-near": spending("near", "85% used, above an alert level"),
  "spending-over": spending("over", "102% used, over the limit"),
  "spending-keys": spending("many-keys", "this week"),
  "spending-unreadable": spending(
    "unreadable",
    "The usage folder cannot be used: a record is not valid",
  ),
  "home-local": {
    scenario: "local",
    open: async (page) => {
      await expect(page.getByText("Doctor found 1 problem.")).toBeVisible();
      await expect(page.getByText("Spending")).toHaveCount(0);
    },
  },
  search: {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("Recent reviews")).toBeVisible();
      const dialog = await openSearch(page, "");
      await expect(dialog.getByRole("option")).toHaveCount(9);
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      const button = page.getByRole("button", { name: /^Search reviews/ });
      await button.click();
      await page.keyboard.press("Escape");
      await expect(button).toBeFocused();
      await page.keyboard.press("/");
      await expect(dialog.getByRole("combobox")).toBeFocused();
    },
  },
  "search-results": {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("Recent reviews")).toBeVisible();
      const dialog = await openSearch(page, "ro");
      await expect(
        dialog.getByRole("option", { name: /<script>alert/ }),
      ).toBeVisible();
      await page.keyboard.press("ArrowUp");
      await expect(dialog.locator("[aria-selected='true']")).toBeInViewport();
    },
  },
  "search-many": {
    scenario: "many-reviews",
    open: async (page) => {
      await expect(page.getByText("Recent reviews")).toBeVisible();
      const dialog = await openSearch(page, "e");
      await expect(dialog.getByText("Findings, first 20 of 32")).toHaveCount(1);
    },
  },
  "search-none": {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("Recent reviews")).toBeVisible();
      const dialog = await openSearch(page, "<b>nothing</b>");
      await expect(
        dialog.locator(".search-note").getByText("<b>nothing</b>"),
      ).toBeVisible();
    },
  },
  "search-loading": {
    scenario: "loading",
    open: async (page) => {
      const dialog = await openSearch(page, "");
      await expect(dialog.locator(".search-note")).toHaveText(
        "Reading the reviews…",
      );
    },
  },
  "search-finding": {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("Recent reviews")).toBeVisible();
      const dialog = await openSearch(page, "totals.go");
      await expect(dialog.getByRole("option")).toHaveCount(1);
      await page.keyboard.press("Enter");
      await expect(dialog).toHaveCount(0);
      await expect(
        page.getByRole("heading", { name: /^Totals skip/ }),
      ).toBeVisible();
    },
  },
  start: {
    scenario: "standard",
    open: async (page) => {
      await page.getByRole("button", { name: "Review this branch" }).click();
      await expect(
        page.getByRole("button", { name: "Start the review" }),
      ).toBeVisible();
    },
  },
  "start-two-commits": {
    scenario: "standard",
    open: async (page) => {
      await page.getByRole("button", { name: "Review this branch" }).click();
      await page.getByRole("radio", { name: /^Two commits/ }).check();
      await page.getByRole("textbox", { name: "Base" }).fill("main");
      await expect(
        page.getByRole("button", { name: "Start the review" }),
      ).toBeEnabled();
    },
  },
  "progress-running": {
    scenario: "running",
    open: async (page) => {
      await page.getByRole("button", { name: /Review running/ }).click();
      await expect(page.getByText(/^Running for 2m 0s/)).toBeVisible();
    },
  },
  "progress-done": {
    scenario: "done",
    open: async (page) => {
      await page.getByRole("button", { name: /Latest review/ }).click();
      await expect(
        page.getByRole("button", { name: "See the findings" }),
      ).toBeVisible();
    },
  },
  findings: {
    scenario: "standard",
    open: async (page) => {
      await nav(page, "Reviews");
      await expect(page.getByRole("region", { name: "Verdict" })).toBeVisible();
      if ((page.viewportSize()?.width ?? 0) >= 1024) {
        await expect(page.locator(".code-line").first()).toBeVisible();
      }
    },
  },
  "finding-detail": {
    scenario: "standard",
    open: async (page) => {
      await nav(page, "Reviews");
      await page.locator(".finding-item").first().click();
      await expect(page.locator(".code-line").first()).toBeVisible();
      await page.getByRole("button", { name: "Show the test" }).click();
      await expect(page.locator(".code-block")).toBeVisible();
    },
  },
  "findings-clean": {
    scenario: "clean",
    open: async (page) => {
      await nav(page, "Reviews");
      await expect(page.getByText("No findings to show")).toBeVisible();
    },
  },
  "findings-ignored": {
    scenario: "ignored",
    open: async (page) => {
      await nav(page, "Reviews");
      await page.getByRole("button", { name: "Ignored (1)" }).click();
      await page.locator(".finding-item").first().click();
      await expect(page.getByText(/^Ignored by you: /)).toBeVisible();
      await expect(page.getByRole("button", { name: "Reopen" })).toBeVisible();
    },
  },
  "finding-ignore-reason": {
    scenario: "ignored",
    open: async (page) => {
      await nav(page, "Reviews");
      await page.locator(".finding-item").first().click();
      await page.getByRole("button", { name: "Ignore", exact: true }).click();
      const form = page.getByRole("form", { name: "Ignore this finding" });
      await form
        .getByRole("textbox", { name: "Why ignore it?" })
        .fill("Rounding follows the bank's rule here.");
      await expect(
        form.getByRole("button", { name: "Ignore", exact: true }),
      ).toBeEnabled();
    },
  },
  settings: {
    scenario: "ignored",
    open: async (page) => {
      await nav(page, "Settings");
      const section = page.getByRole("region", { name: "Ignored findings" });
      await expect(
        section.getByRole("button", { name: /^Reopen F-/ }),
      ).toHaveCount(2);
    },
  },
  "settings-empty": {
    scenario: "standard",
    open: async (page) => {
      await nav(page, "Settings");
      await expect(page.getByText(/^You ignore no finding/)).toBeVisible();
    },
  },
  doctor: {
    scenario: "standard",
    open: async (page) => {
      await nav(page, "Doctor");
      await expect(
        page.getByRole("status").getByText("1 problem", { exact: true }),
      ).toBeVisible();
    },
  },
  setup: {
    scenario: "standard",
    open: async (page) => {
      await nav(page, "Setup");
      await expect(page.getByText("Current setup")).toBeVisible();
    },
  },
  "setup-first": {
    scenario: "setup-opens",
    open: async (page) => {
      await expect(
        page.getByRole("heading", { name: "Where should the two models run?" }),
      ).toBeVisible();
      await expect(page.getByRole("navigation")).toHaveCount(0);
    },
  },
  "setup-first-canceled": {
    scenario: "setup-opens",
    open: async (page) => {
      await press(page, "Cancel");
      await expect(
        page.getByRole("button", { name: "Set up this repository" }),
      ).toBeVisible();
      await expect(page.getByText("Setup needed")).toBeVisible();
      await expect(page.getByText("trestle init")).toHaveCount(1);
      await expect(page.getByRole("navigation")).toHaveCount(0);
    },
  },
  "setup-first-refused": {
    scenario: "setup-first-refused",
    expected: /status of 409/,
    open: async (page) => {
      await expect(page.getByRole("alert")).toContainText(
        "A setup is already in progress",
      );
      await expect(
        page.getByRole("button", { name: "Try again" }),
      ).toBeVisible();
    },
  },
  reload: {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("Doctor found 1 problem.")).toBeVisible();
      await page.reload();
      await expect(page.getByText("Doctor found 1 problem.")).toBeVisible();
      expect(page.url()).not.toContain("token");
    },
  },
  "setup-start": setup("setup-start", "Nothing is saved until the last step."),
  "setup-found": setup(
    "setup-found",
    "Ollama is running at http://127.0.0.1:11434/v1 with 4 models.",
    async (page) => {
      await expect(
        page.getByRole("radio", { name: /This machine/ }),
      ).not.toBeChecked();
      await expect(page.getByText("Found Ollama")).toBeVisible();
    },
  ),
  "setup-nothing-picked": setup(
    "setup-start",
    "Choose where the models run.",
    (page) => press(page, "Continue to models"),
  ),
  "setup-busy": setup("setup-busy", "Working on it…"),
  "setup-key": setup("setup-key", /It is never shown again/, async (page) => {
    const key = page.getByLabel("OpenRouter API key");
    await key.fill("synthetic-key-for-this-test");
    await press(page, "Continue to models");
    await expect(key).toHaveValue("");
    await expect(page.locator("body")).not.toContainText("synthetic");
  }),
  "setup-key-set": setup("setup-key-set", /is set \(from the environment\)/),
  "setup-key-entered": setup(
    "setup-key-entered",
    "You entered a key of 73 characters, ending in 9f2c.",
  ),
  "setup-key-unusable": setup(
    "setup-key-unusable",
    /^The saved key cannot be used/,
  ),
  "setup-current": setup("setup-current", "Current"),
  "setup-no-server": setup("setup-local-none", "Choose a server.", (page) =>
    press(page, "Continue to models"),
  ),
  "setup-key-refused": setup(
    "setup-key-refused",
    /That is not a usable API key/,
  ),
  "setup-local": setup("setup-local", "Found Ollama"),
  "setup-local-none": setup(
    "setup-local-none",
    /No model server is answering/,
    async (page) => {
      await page.getByLabel("Another address on this machine").check();
      await expect(page.getByLabel("Server API address")).toBeVisible();
    },
  ),
  "setup-ollama": setup("setup-ollama", "ollama signin"),
  "setup-ollama-routes": setup(
    "setup-ollama-routes",
    /Ollama on this machine passes/,
  ),
  "setup-ollama-empty": setup("setup-ollama-empty", /lists 0 Ollama Cloud/),
  "setup-signin": setup(
    "setup-signin",
    /counts toward the usage of your Ollama plan/,
    (page) =>
      expect(
        page.getByRole("button", { name: "Send the test message" }),
      ).toBeVisible(),
  ),
  "setup-signin-refused": setup(
    "setup-signin-refused",
    /is not signed in to Ollama Cloud/,
    (page) =>
      expect(
        page.getByRole("button", { name: "Send the test message again" }),
      ).toBeVisible(),
  ),
  "setup-scanner": setup(
    "setup-scanner",
    "Turn this on to continue without the scanner.",
    (page) => press(page, "Continue to models"),
  ),
  "setup-models": setup("setup-models", /26 more/),
  "setup-models-search": setup(
    "setup-models",
    "Use “unusual-x” exactly as typed",
    async (page) => {
      const search = page.getByLabel("Search, or type an exact ID");
      await search.first().fill("unusual-x");
      await search.last().fill("<b>");
      await expect(
        page.getByText("vendor/<b>unusual</b>-model").first(),
      ).toBeVisible();
    },
  ),
  "setup-models-chosen": setup(
    "setup-models-chosen",
    /^Limits: context 163840/,
  ),
  "setup-models-refused": setup(
    "setup-models-refused",
    /That is the same model as the finder/,
  ),
  "setup-models-unread": setup(
    "setup-models-unread",
    "Read the model list again",
  ),
  "setup-spending": setup("setup-spending", /OpenRouter reports/),
  "setup-spending-refused": setup(
    "setup-spending-refused",
    /Type an amount in US dollars/,
  ),
  "setup-spending-unset": setup(
    "setup-spending-unset",
    /does not charge per token/,
  ),
  "setup-checks": setup("setup-checks", /The sandbox is not available/),
  "setup-review": setup("setup-review", "Confirm and save"),
  "setup-review-failed": setup("setup-review-failed", /the disk is full/),
  "setup-evidence": setup("setup-evidence", "Redirected to"),
  "setup-saved": setup(
    "setup-saved",
    /The key was not saved in ~\/\.config\/open-trestle\/credentials/,
  ),
  "setup-change": setup("setup-change", "Change setup"),
  "setup-change-key": setup(
    "setup-change",
    /when you press Save\. It is never shown again/,
    (page) => press(page, "Change: API key"),
  ),
  "setup-change-checks": setup(
    "setup-change",
    /no access to your home folder/,
    (page) => press(page, "Change: Repository checks"),
  ),
  "setup-changed": setup("setup-changed", /^Saved a \$12\.00/),
  "setup-blocked": setup("setup-blocked", /no finished Open Trestle setup/),
  "setup-refused": {
    scenario: "setup-refused",
    expected: /status of 409/,
    open: async (page) => {
      await page.getByRole("button", { name: "Change setup" }).click();
      await expect(page.getByRole("alert")).toContainText(
        "A review is running.",
      );
    },
  },
  "home-loading": {
    scenario: "loading",
    open: async (page) => {
      await expect(
        page.getByRole("status").filter({ hasText: "Loading the repository" }),
      ).toBeVisible();
    },
  },
  "reviews-loading": {
    scenario: "loading",
    open: async (page) => {
      await nav(page, "Reviews");
      await expect(
        page.getByRole("status").filter({ hasText: "Loading the reviews" }),
      ).toBeVisible();
    },
  },
  "reviews-none": {
    scenario: "first",
    open: async (page) => {
      await nav(page, "Reviews");
      await expect(page.getByText("No review yet")).toBeVisible();
    },
  },
  "home-error": {
    scenario: "failing",
    expected: /status of 500/,
    open: async (page) => {
      await expect(page.getByRole("alert")).toContainText(
        "The repository cannot be read",
      );
    },
  },
  "stop-dialog": {
    scenario: "running",
    open: async (page) => {
      await page.getByRole("button", { name: /Review running/ }).click();
      await page.getByRole("button", { name: "Stop review" }).click();
      await expect(
        page.getByRole("alertdialog", { name: "Stop the review?" }),
      ).toBeVisible();
      await expect(
        page.getByRole("button", { name: "Keep running" }),
      ).toBeFocused();
    },
  },
  "connection-lost": {
    scenario: "lost",
    expected: /ERR_EMPTY_RESPONSE|ERR_CONNECTION/,
    open: async (page) => {
      await page.getByRole("button", { name: /Review running/ }).click();
      await expect(
        page.getByText("Lost the connection to trestle ui. Trying again."),
      ).toBeVisible();
    },
  },
  "chat-empty": {
    scenario: "standard",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(chat.getByText(/^Ask why this is a problem/)).toBeVisible();
      await expect(
        chat.getByText(/^Sending shares your message/),
      ).toContainText("OpenRouter, zero data retention");
      await expect(
        chat.getByRole("button", { name: "Send", exact: true }),
      ).toBeDisabled();
    },
  },
  "chat-draft": {
    scenario: "standard",
    open: async (page) => {
      const chat = await openChat(page);
      await chat
        .getByRole("textbox", { name: "Your message" })
        .fill("Refunds are always negative.\nIs math.Round enough?");
      await expect(chat.getByText("50 of 2048 bytes")).toBeVisible();
      await expect(
        chat.getByRole("button", { name: "Send", exact: true }),
      ).toBeEnabled();
    },
  },
  "chat-too-long": {
    scenario: "standard",
    open: async (page) => {
      const chat = await openChat(page);
      await chat
        .getByRole("textbox", { name: "Your message" })
        .fill("é".repeat(1025));
      await expect(chat.getByText("2050 of 2048 bytes")).toBeVisible();
      await expect(
        chat.getByRole("button", { name: "Send", exact: true }),
      ).toBeDisabled();
    },
  },
  "chat-answered": {
    scenario: "discussed",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByText("Withdrawn by this discussion"),
      ).toBeVisible();
      await expect(chat.getByText(/<img src=x onerror=alert/)).toBeVisible();
      await expect(chat.locator("img")).toHaveCount(0);
      await expect(chat.getByText(/up to \$0\.05 is counted/)).toBeVisible();
    },
  },
  "finding-withdrawn": {
    scenario: "discussed",
    open: async (page) => {
      await nav(page, "Reviews");
      await expect(
        page.locator(".finding-item").first().getByText("Withdrawn"),
      ).toBeVisible();
    },
  },
  "chat-waiting": {
    scenario: "answering",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(chat.getByText("Checking again")).toBeVisible();
      await expect(chat.getByText("12s")).toBeVisible();
      await expect(chat.getByPlaceholder(waiting)).toBeVisible();
      await expect(
        chat.getByRole("button", { name: "Stop the answer" }),
      ).toBeEnabled();
    },
  },
  "chat-waiting-home": {
    scenario: "answering",
    open: async (page) => {
      await expect(
        page.getByRole("button", { name: /Checker answering/ }),
      ).toBeVisible();
    },
  },
  "chat-stopping": {
    scenario: "stopping",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByRole("button", { name: "Stopping…" }),
      ).toBeDisabled();
    },
  },
  "chat-busy-elsewhere": {
    scenario: "elsewhere",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByText("The checker is answering about another finding."),
      ).toBeVisible();
    },
  },
  "chat-refused": {
    scenario: "refused",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByText(
          "An API key of this setup is at its spending limit. Nothing was sent.",
        ),
      ).toBeVisible();
      await expect(chat.getByText("trestle usage")).toBeVisible();
      await expect(
        chat.getByRole("textbox", { name: "Your message" }),
      ).toHaveValue(/^Padding happens/);
    },
  },
  "chat-not-kept": {
    scenario: "unkept",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByText("Not kept in the review history"),
      ).toBeVisible();
      await expect(chat.getByText("The answer was not kept")).toBeVisible();
    },
  },
  "chat-not-saved": {
    scenario: "unsaved",
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByText(
          "This review was not saved, so its findings cannot be discussed.",
        ),
      ).toBeVisible();
      await expect(chat.getByRole("textbox")).toHaveCount(0);
    },
  },
  "chat-connection-lost": {
    scenario: "unreachable",
    expected: /ERR_EMPTY_RESPONSE|ERR_CONNECTION/,
    open: async (page) => {
      const chat = await openChat(page);
      await expect(
        chat.getByText("Lost the connection to trestle ui. Trying again."),
      ).toBeVisible();
    },
  },
};

export async function openScreen(page: Page, screen: Screen) {
  await page.clock.setFixedTime(now);
  await page.goto(`/#token=${tokenFor(screen.scenario)}`);
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await screen.open(page);
}
