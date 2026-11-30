import { useId, useState, type ReactNode } from "react";
import type { ReviewerRow, Step } from "./progress";

// Look is how a step or a reviewer is drawn.
export type Look = "pending" | "running" | "done" | "failed" | "skipped";

export const stepLook: Record<Step["state"], Look> = {
  pending: "pending",
  active: "running",
  done: "done",
  skipped: "skipped",
  stopped: "failed",
};

export const reviewerLook: Record<ReviewerRow["state"], Look> = {
  pending: "pending",
  running: "running",
  done: "done",
  stopped: "failed",
};

type Point = [number, number];

const stroke = 1.6;

function points(list: Point[]): string {
  return list
    .map(([x, y]) => `${Math.round(x * 10) / 10},${Math.round(y * 10) / 10}`)
    .join(" ");
}

// span is the chamfered deck over step i, raised by lift.
function span(i: number, lift: number): Point[] {
  const x = 100 * i;
  const y = 26 - lift;
  return [
    [x + 12, y],
    [x + 88, y],
    [x + 94, y + 5],
    [x + 94, y + 10],
    [x + 86, y + 18],
    [x + 14, y + 18],
    [x + 6, y + 10],
    [x + 6, y + 5],
  ];
}

// pier is a leg centred on x that leans outward: side is -1 on the left
// half, 1 on the right half and 0 in the middle. Its foot is cut to scale.
function pier(x: number, top: number, foot: number, side: number): Point[] {
  const s = side || 1;
  const a = x - side * 12;
  const b = x + side * 12;
  const cut = foot / 34;
  return [
    [a + (s * top) / 2, 50],
    [a - (s * top) / 2, 50],
    [b - (s * foot) / 2, 100],
    [b - (s * foot) / 2 + s * 2.5 * cut, 100 + 2 * cut],
    [b + s * (foot / 2 - 3 * cut), 100 + 2 * cut],
    [b + (s * foot) / 2, 100 - cut],
  ];
}

// group is the look of several reviewers drawn as one leg.
function group(looks: Look[]): Look {
  for (const look of ["running", "failed", "pending"] as const) {
    if (looks.includes(look)) {
      return look;
    }
  }
  return "done";
}

// useLanded is the keys whose look went from running to done while shown,
// so a span lands then and not when the page opens or reconnects.
function useLanded(items: [string, Look][]): ReadonlySet<string> {
  const now = JSON.stringify(items);
  const [seen, setSeen] = useState(now);
  const [landed, setLanded] = useState<ReadonlySet<string>>(new Set());
  if (seen !== now) {
    const before = new Map(JSON.parse(seen) as [string, Look][]);
    const next = new Set<string>();
    for (const [key, look] of items) {
      const ran = landed.has(key) || before.get(key) === "running";
      if (look === "done" && ran) {
        next.add(key);
      }
    }
    setSeen(now);
    setLanded(next);
  }
  return landed;
}

// paint is the fill and the dashes that the stylesheet cannot give: the
// patterns have ids of their own, and the dashes follow the stroke.
function paint(look: Look, id: string, part: "span" | "pier") {
  let fill: string | undefined;
  if (look === "running" && part === "span") {
    fill = `url(#${id}h)`;
  } else if (look === "failed") {
    fill = `url(#${id}x)`;
  }
  let dashes: number[] = [];
  if (look === "pending") {
    dashes = [2.4, 1.8];
  } else if (look === "skipped") {
    dashes = [0.1, 2.8];
  }
  return {
    fill,
    strokeDasharray:
      dashes.length > 0
        ? dashes.map((dash) => (dash * stroke).toFixed(2)).join(" ")
        : undefined,
    strokeLinecap: look === "skipped" ? ("round" as const) : undefined,
  };
}

// Piers draws the steps of a review as piers under a span. The step that
// finds problems has one slim leg per reviewer when several run at once.
export function Piers({
  steps,
  reviewers,
  passed,
}: {
  steps: Step[];
  reviewers: ReviewerRow[];
  passed: number;
}) {
  const id = useId().replace(/[^\w-]/g, "");
  const looks = steps.map((step) => stepLook[step.state]);
  const landed = useLanded([
    ...steps.map((step, i): [string, Look] => [step.key, looks[i]!]),
    ...reviewers.map((row): [string, Look] => [
      `@${row.name}`,
      reviewerLook[row.state],
    ]),
  ]);
  const middle = (steps.length - 1) / 2;
  const parts: ReactNode[] = [];
  const live = (key: string, child: ReactNode) => (
    <g key={key} className="pulse" filter={`url(#${id}g)`}>
      {child}
    </g>
  );

  steps.forEach((step, i) => {
    const look = looks[i]!;
    const x = 100 * i + 50;
    const side = i < middle ? -1 : i > middle ? 1 : 0;
    let legs = [look];
    if (step.key === "find" && reviewers.length > 1) {
      const count = Math.min(reviewers.length, 4);
      legs = Array.from({ length: count }, (_, leg) =>
        look === "running"
          ? group(
              reviewers
                .filter(
                  (_, r) => Math.floor((r * count) / reviewers.length) === leg,
                )
                .map((row) => reviewerLook[row.state]),
            )
          : look,
      );
    }
    const gap = 42 / legs.length;
    legs.forEach((leg, j) => {
      const shape = (
        <polygon
          key={`${step.key}-leg-${j}`}
          className={`pier is-${leg}`}
          points={points(
            pier(
              x + (j - (legs.length - 1) / 2) * gap,
              legs.length > 1 ? 26 / legs.length : 28,
              legs.length > 1 ? 26 / legs.length : 34,
              side,
            ),
          )}
          {...paint(leg, id, "pier")}
        />
      );
      parts.push(
        leg === "running" ? live(`${step.key}-live-${j}`, shape) : shape,
      );
    });

    const deck = (
      <polygon
        key={`${step.key}-span`}
        className={`span is-${look}${landed.has(step.key) ? " settle" : ""}`}
        points={points(span(i, look === "running" ? 8 : 0))}
        transform={
          look === "failed" ? `rotate(6 ${100 * i + 6} 36)` : undefined
        }
        {...paint(look, id, "span")}
      />
    );
    parts.push(look === "running" ? live(`${step.key}-live`, deck) : deck);
  });

  return (
    <div
      className="piers"
      role="progressbar"
      aria-label="Steps done"
      aria-valuemin={0}
      aria-valuemax={steps.length}
      aria-valuenow={passed}
      aria-valuetext={`${passed} of ${steps.length} steps done`}
    >
      <svg
        className="piers-art"
        viewBox={`0 0 ${100 * steps.length} 112`}
        strokeWidth={stroke}
        strokeLinejoin="round"
        aria-hidden="true"
        focusable="false"
      >
        <defs>
          <pattern
            id={`${id}h`}
            width="8"
            height="8"
            patternUnits="userSpaceOnUse"
            patternTransform="rotate(45)"
          >
            <rect className="hatch-ground" width="8" height="8" />
            <rect className="hatch-line" width="3" height="8" />
          </pattern>
          <pattern
            id={`${id}x`}
            width="7"
            height="7"
            patternUnits="userSpaceOnUse"
          >
            <rect className="cross-ground" width="7" height="7" />
            <path className="cross-line" d="M0 0 7 7M7 0 0 7" />
          </pattern>
          <filter id={`${id}g`} x="-40%" y="-80%" width="180%" height="260%">
            <feGaussianBlur in="SourceGraphic" stdDeviation="2.6" result="b" />
            <feComponentTransfer in="b" result="c">
              <feFuncA type="linear" slope="0.75" />
            </feComponentTransfer>
            <feMerge>
              <feMergeNode in="c" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
        </defs>
        {parts}
      </svg>
    </div>
  );
}

// StateGlyph marks the state of a step or a reviewer next to its words.
export function StateGlyph({ look }: { look: Look }) {
  const square = "3,1 9,1 11,3 11,9 9,11 3,11 1,9 1,3";
  let shape: ReactNode;
  if (look === "done") {
    shape = <polygon points={square} />;
  } else if (look === "running") {
    shape = (
      <>
        <polygon className="glyph-ring" points={square} />
        <rect x="4" y="4" width="4" height="4" />
      </>
    );
  } else if (look === "failed") {
    shape = <path d="M2.5 2.5 9.5 9.5M9.5 2.5 2.5 9.5" />;
  } else if (look === "skipped") {
    shape = <path d="M2 6h8" />;
  } else {
    shape = <polygon className="glyph-ring" points={square} />;
  }
  return (
    <svg
      className={`glyph is-${look}`}
      viewBox="0 0 12 12"
      width="12"
      height="12"
      aria-hidden="true"
      focusable="false"
    >
      {shape}
    </svg>
  );
}
