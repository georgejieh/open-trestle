import { expect, type Page } from "@playwright/test";

// The fixture server reads the scenario from the session token: its name in
// hex, padded with zeros to the 64 characters trestle ui uses.
export function tokenFor(scenario: string): string {
  return Buffer.from(scenario).toString("hex").padEnd(64, "0");
}

// Every screen opens at this time, so "Today" and running times stay fixed.
export const now = new Date("2026-11-28T12:00:00Z");

export interface Screen {
  scenario: string;
  open: (page: Page) => Promise<void>;
}

async function nav(page: Page, name: string) {
  await page.getByRole("button", { name, exact: true }).click();
}

export const screens: Record<string, Screen> = {
  home: {
    scenario: "standard",
    open: async (page) => {
      await expect(page.getByText("1 problem found by doctor.")).toBeVisible();
    },
  },
  "home-first": {
    scenario: "first",
    open: async (page) => {
      await expect(page.getByText(/Your first review takes/)).toBeVisible();
    },
  },
  "home-unset": {
    scenario: "unset",
    open: async (page) => {
      await expect(page.getByText("Setup needed")).toBeVisible();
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
};

export async function openScreen(page: Page, screen: Screen) {
  await page.clock.setFixedTime(now);
  await page.goto(`/#token=${tokenFor(screen.scenario)}`);
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await screen.open(page);
}
