// Checks every screen of the web UI in each window size and colour scheme
// (see playwright.config.ts): no axe violations of WCAG 2 A and AA, a sound
// layout (geometry.ts), a visible focus ring on every Tab stop (focus.ts),
// and, on Linux only, a screenshot that matches its baseline.
//
// Screenshots differ between operating systems, so the baselines are made on
// Linux, the CI runner, and only when OPEN_TRESTLE_VISUAL=1. To make or
// update them, on a Linux machine with Chromium installed:
//
//   cd ui
//   npx playwright install --with-deps chromium
//   OPEN_TRESTLE_VISUAL=1 npm run e2e -- --update-snapshots
//   git add e2e/screens.spec.ts-snapshots
//
// Then commit the PNG files. With the baselines committed, CI can turn the
// screenshot test on by setting OPEN_TRESTLE_VISUAL=1.
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import { openScreen, screens } from "./fixtures";
import { walkFocus } from "./focus";
import { checkGeometry, checkTouch } from "./geometry";

const visual =
  process.platform === "linux" && process.env.OPEN_TRESTLE_VISUAL === "1";

for (const [name, screen] of Object.entries(screens)) {
  test.describe(name, () => {
    test("is accessible, laid out soundly and focusable", async ({ page }) => {
      const errors: string[] = [];
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("console", (message) => {
        if (
          message.type() === "error" &&
          !screen.expected?.test(message.text())
        ) {
          errors.push(message.text());
        }
      });
      await openScreen(page, screen);

      const axe = await new AxeBuilder({ page })
        .withTags(["wcag2a", "wcag2aa"])
        .analyze();
      expect
        .soft(
          axe.violations.map(
            (violation) =>
              `${violation.id}: ${violation.nodes
                .map((node) => node.target.join(" "))
                .join(", ")}`,
          ),
          "axe violations",
        )
        .toEqual([]);

      expect.soft(await checkGeometry(page), "layout defects").toEqual([]);
      if (test.info().project.name.startsWith("phone")) {
        expect.soft(await checkTouch(page), "touch sizes").toEqual([]);
      }
      expect.soft(await walkFocus(page), "focus defects").toEqual([]);
      expect.soft(errors, "page errors").toEqual([]);
    });

    test("matches its screenshot", async ({ page }) => {
      test.skip(
        !visual,
        "Screenshots run on Linux with OPEN_TRESTLE_VISUAL=1.",
      );
      await openScreen(page, screen);
      await expect(page).toHaveScreenshot(`${name}.png`, {
        fullPage: true,
        animations: "disabled",
      });
    });
  });
}
