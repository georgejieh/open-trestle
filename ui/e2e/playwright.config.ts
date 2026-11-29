import { existsSync } from "node:fs";
import { chromium, defineConfig, devices } from "@playwright/test";

const port = Number(process.env.OPEN_TRESTLE_E2E_PORT ?? 4174);

// CI installs Playwright's Chromium. On a Windows machine without it, the
// checks use the installed Microsoft Edge instead.
const channel =
  !process.env.CI &&
  process.platform === "win32" &&
  !existsSync(chromium.executablePath())
    ? "msedge"
    : undefined;

const sizes = [
  { name: "wide", width: 1440, height: 900 },
  { name: "window", width: 1200, height: 800 },
  { name: "tablet", width: 768, height: 1024 },
  { name: "phone", width: 375, height: 800 },
];

export default defineConfig({
  testDir: ".",
  outputDir: "../test-results",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  workers: process.env.CI ? 2 : 3,
  reporter: process.env.CI ? "list" : [["list"]],
  use: {
    ...devices["Desktop Chrome"],
    channel,
    baseURL: `http://127.0.0.1:${port}`,
    locale: "en-US",
    timezoneId: "UTC",
    reducedMotion: "reduce",
    trace: "off",
  },
  projects: sizes.flatMap((size) =>
    (["light", "dark"] as const).map((scheme) => ({
      name: `${size.name}-${scheme}`,
      use: {
        viewport: { width: size.width, height: size.height },
        colorScheme: scheme,
        ...(size.name === "phone" ? { isMobile: true, hasTouch: true } : {}),
      },
    })),
  ),
  webServer: {
    command: "node server.mjs",
    url: `http://127.0.0.1:${port}/healthz`,
    reuseExistingServer: false,
    timeout: 20_000,
  },
});
