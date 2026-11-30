import type { Page } from "@playwright/test";

// checkTouch returns the buttons and links smaller than 44px in a window
// with a coarse pointer, and says so when the pointer is not coarse.
export function checkTouch(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    if (!matchMedia("(pointer: coarse)").matches) {
      return ["the pointer is not coarse"];
    }
    return Array.from(document.querySelectorAll("button, summary"))
      .map((element) => ({ element, box: element.getBoundingClientRect() }))
      .filter(({ box }) => box.width > 0 && box.height < 43.5)
      .map(
        ({ element, box }) =>
          `"${element.textContent}" is ${box.height}px high`,
      );
  });
}

// checkGeometry looks for layout defects the eye misses: an element wider
// than its parent, a page that scrolls sideways, text cut off by overflow:
// hidden, interactive elements on top of each other, and elements of one
// data-align group whose left edges differ. Content inside a scroll box is
// checked too, also where it is scrolled out of view: within a box that
// scrolls sideways an element may be wider than its parent but not than what
// the box scrolls through, and elements that scroll together are compared
// where they are, not where the box shows them. It returns one line per
// defect.
export function checkGeometry(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const problems: string[] = [];
    const name = (element: Element): string => {
      const classes =
        typeof element.className === "string" && element.className.trim()
          ? `.${element.className.trim().split(/\s+/).join(".")}`
          : "";
      const text = (element.textContent ?? "").trim().slice(0, 24);
      return `${element.tagName.toLowerCase()}${classes}${text ? ` "${text}"` : ""}`;
    };
    const style = (element: Element) => getComputedStyle(element);
    const scrolls = (element: Element) => {
      const { overflowX, overflowY } = style(element);
      return (
        ["auto", "scroll"].includes(overflowX) ||
        ["auto", "scroll"].includes(overflowY)
      );
    };
    const shown = (element: Element): boolean => {
      const box = element.getBoundingClientRect();
      if (box.width === 0 && box.height === 0) {
        return false;
      }
      if (element.closest(".visually-hidden, svg")) {
        return false;
      }
      return style(element).visibility !== "hidden";
    };
    const within = (element: Element, test: (item: Element) => boolean) => {
      for (let item = element.parentElement; item; item = item.parentElement) {
        if (test(item)) {
          return true;
        }
      }
      return false;
    };
    // scroller is the scroll box an element moves with, if any.
    const scroller = (element: Element): Element | null => {
      for (let item = element.parentElement; item; item = item.parentElement) {
        if (scrolls(item)) {
          return item;
        }
      }
      return null;
    };
    const pinned = (element: Element) =>
      ["fixed", "sticky"].includes(style(element).position) ||
      within(element, (item) =>
        ["fixed", "sticky"].includes(style(item).position),
      );

    // visible is the part of an element that its scrollers show.
    const visible = (element: Element) => {
      const { left, top, right, bottom } = element.getBoundingClientRect();
      const part = { left, top, right, bottom };
      for (let item = element.parentElement; item; item = item.parentElement) {
        if (scrolls(item)) {
          const box = item.getBoundingClientRect();
          part.left = Math.max(part.left, box.left);
          part.top = Math.max(part.top, box.top);
          part.right = Math.min(part.right, box.right);
          part.bottom = Math.min(part.bottom, box.bottom);
        }
      }
      return part;
    };

    const root = document.documentElement;
    if (root.scrollWidth > root.clientWidth) {
      problems.push(
        `the page scrolls sideways by ${root.scrollWidth - root.clientWidth}px`,
      );
    }

    const all = Array.from(document.body.querySelectorAll("*")).filter(shown);
    for (const element of all) {
      const parent = element.parentElement;
      const position = style(element).position;
      if (!parent || parent === document.body) {
        continue;
      }
      if (position === "absolute" || position === "fixed") {
        continue;
      }
      const box = element.getBoundingClientRect();
      // A box that scrolls sideways holds content as wide as it scrolls.
      const sideways = scroller(element);
      if (sideways && sideways.scrollWidth > sideways.clientWidth + 1) {
        const start =
          sideways.getBoundingClientRect().left +
          sideways.clientLeft -
          sideways.scrollLeft;
        if (
          box.left < start - 1 ||
          box.right > start + sideways.scrollWidth + 1
        ) {
          problems.push(
            `${name(element)} overflows what ${name(sideways)} scrolls through`,
          );
        }
        continue;
      }
      const outer = parent.getBoundingClientRect();
      if (box.left < outer.left - 1 || box.right > outer.right + 1) {
        problems.push(
          `${name(element)} overflows ${name(parent)} (${Math.round(box.left)}-${Math.round(box.right)} in ${Math.round(outer.left)}-${Math.round(outer.right)})`,
        );
      }
    }

    for (const element of all) {
      const { overflowX, overflowY } = style(element);
      const clips = [overflowX, overflowY].some(
        (value) => value === "hidden" || value === "clip",
      );
      if (!clips || scrolls(element)) {
        continue;
      }
      if (
        element.scrollWidth > element.clientWidth + 1 ||
        element.scrollHeight > element.clientHeight + 1
      ) {
        problems.push(`${name(element)} cuts off its content`);
      }
    }

    // An open dialog covers the page, which nothing can reach then.
    const dialog = document.querySelector("dialog:modal") ?? document.body;
    const interactive = all.filter(
      (element) =>
        dialog.contains(element) &&
        element.matches(
          "a[href], button, input, select, textarea, summary, [tabindex]:not([tabindex='-1'])",
        ),
    );
    for (let one = 0; one < interactive.length; one++) {
      for (let two = one + 1; two < interactive.length; two++) {
        const a = interactive[one]!;
        const b = interactive[two]!;
        if (a.contains(b) || b.contains(a) || pinned(a) !== pinned(b)) {
          continue;
        }
        // Elements of one scroll box overlap wherever it is scrolled to.
        const together = scroller(a) !== null && scroller(a) === scroller(b);
        const p = together ? a.getBoundingClientRect() : visible(a);
        const q = together ? b.getBoundingClientRect() : visible(b);
        const width = Math.min(p.right, q.right) - Math.max(p.left, q.left);
        const height = Math.min(p.bottom, q.bottom) - Math.max(p.top, q.top);
        if (width > 1 && height > 1) {
          problems.push(`${name(a)} overlaps ${name(b)}`);
        }
      }
    }

    const groups = new Map<string, Element[]>();
    for (const element of Array.from(
      document.querySelectorAll("[data-align]"),
    ).filter(shown)) {
      const group = element.getAttribute("data-align") ?? "";
      groups.set(group, [...(groups.get(group) ?? []), element]);
    }
    for (const [group, members] of groups) {
      const lefts = members.map(
        (element) => element.getBoundingClientRect().left,
      );
      if (Math.max(...lefts) - Math.min(...lefts) > 1) {
        problems.push(
          `data-align="${group}" is not one edge: ${members
            .map(
              (element, index) =>
                `${name(element)} at ${lefts[index]!.toFixed(1)}`,
            )
            .join(", ")}`,
        );
      }
    }
    return problems;
  });
}
