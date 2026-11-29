import type { Page } from "@playwright/test";

// walkFocus tabs through the page and returns every focused element that
// shows no focus ring or that something else covers.
export async function walkFocus(page: Page): Promise<string[]> {
  const problems: string[] = [];
  const seen = new Set<string>();
  const count = await page
    .locator("a[href], button, input, select, textarea, summary, [tabindex]")
    .count();
  for (let step = 0; step < count + 4; step++) {
    await page.keyboard.press("Tab");
    const focus = await page.evaluate(() => {
      const element = document.activeElement;
      if (!element || element === document.body) {
        return null;
      }
      const path: string[] = [];
      for (
        let item: Element | null = element;
        item;
        item = item.parentElement
      ) {
        path.unshift(
          `${item.tagName}:${Array.from(item.parentElement?.children ?? []).indexOf(item)}`,
        );
      }
      const css = getComputedStyle(element);
      const box = element.getBoundingClientRect();
      const x = Math.min(
        Math.max(box.left + box.width / 2, 0),
        window.innerWidth - 1,
      );
      const y = Math.min(
        Math.max(box.top + box.height / 2, 0),
        window.innerHeight - 1,
      );
      const top = document.elementFromPoint(x, y);
      return {
        key: path.join("/"),
        label: `${element.tagName.toLowerCase()} "${(element.textContent ?? element.getAttribute("aria-label") ?? "").trim().slice(0, 30)}"`,
        ring: css.outlineStyle !== "none" && parseFloat(css.outlineWidth) >= 2,
        visible: element.matches(":focus-visible"),
        covered: top !== null && top !== element && !element.contains(top),
      };
    });
    if (focus === null) {
      continue;
    }
    if (seen.has(focus.key)) {
      break;
    }
    seen.add(focus.key);
    if (!focus.visible || !focus.ring) {
      problems.push(`${focus.label} shows no focus ring`);
    }
    if (focus.covered) {
      problems.push(`${focus.label} is covered when focused`);
    }
  }
  if (seen.size === 0) {
    problems.push("Tab reached nothing");
  }
  return problems;
}
