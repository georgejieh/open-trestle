import type { ReactNode } from "react";
import type { RowState } from "./types";

// Every icon is drawn on a 16 unit grid with a 1.75 stroke in currentColor.
function Svg({
  className,
  size = 16,
  children,
}: {
  className?: string;
  size?: number;
  children: ReactNode;
}) {
  return (
    <svg
      className={className ? `icon ${className}` : "icon"}
      viewBox="0 0 16 16"
      width={size}
      height={size}
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {children}
    </svg>
  );
}

// Mark is the brand mark: a span on two piers, the gap under it a T. The
// stylesheet colours the span, the left pier and the right pier.
export function Mark() {
  return (
    <svg
      className="brand-mark"
      viewBox="180 360 900 620"
      width="26"
      height="18"
      strokeWidth="20"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      <path
        className="mark-span"
        d="M285,393 L975,393 L1035,445 L1035,468 L905,612 L885,612 L832,532 L818,530 L442,530 L428,532 L375,612 L355,612 L225,468 L225,445 Z"
      />
      <path
        className="mark-left"
        d="M368,640 L535,640 L425,935 L405,945 L225,945 L208,925 Z"
      />
      <path
        className="mark-right"
        d="M892,640 L725,640 L835,935 L855,945 L1035,945 L1052,925 Z"
      />
    </svg>
  );
}

export function CheckIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path d="m3.5 8.5 3 3 6-7" />
    </Svg>
  );
}

export function CrossIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path d="m4.5 4.5 7 7M11.5 4.5l-7 7" />
    </Svg>
  );
}

export function AlertIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path d="M8 3.5v5.5" />
      <path d="M8 12.25v.01" strokeWidth="2.25" />
    </Svg>
  );
}

export function DashIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path d="M4.5 8h7" />
    </Svg>
  );
}

export function RunningIcon() {
  return (
    <Svg className="spin">
      <circle cx="8" cy="8" r="5.5" strokeOpacity="0.25" />
      <path d="M8 2.5a5.5 5.5 0 0 1 5.5 5.5" />
    </Svg>
  );
}

export function SearchIcon() {
  return (
    <Svg>
      <circle cx="7" cy="7" r="4.25" />
      <path d="m10.25 10.25 3.25 3.25" />
    </Svg>
  );
}

export function PlayIcon() {
  return (
    <Svg size={20}>
      <path d="M5 3.5v9l7.5-4.5Z" />
    </Svg>
  );
}

export function ArrowLeftIcon() {
  return (
    <Svg>
      <path d="M10 3.5 5.5 8l4.5 4.5" />
    </Svg>
  );
}

export function HomeIcon() {
  return (
    <Svg size={20}>
      <path d="M2.5 7.25 8 2.75l5.5 4.5V13a.75.75 0 0 1-.75.75H10V10H6v3.75H3.25A.75.75 0 0 1 2.5 13Z" />
    </Svg>
  );
}

export function ReviewsIcon() {
  return (
    <Svg size={20}>
      <path d="M3 3.75h10M3 8h10M3 12.25h6" />
    </Svg>
  );
}

export function SetupIcon() {
  return (
    <Svg size={20}>
      <path d="M2.75 4.5h4M10.25 4.5h3M2.75 11.5h2M8.25 11.5h5" />
      <circle cx="8.5" cy="4.5" r="1.75" />
      <circle cx="6.5" cy="11.5" r="1.75" />
    </Svg>
  );
}

export function SettingsIcon() {
  return (
    <Svg size={20}>
      <circle cx="8" cy="8" r="2.25" />
      <path d="M8 1.75v2M8 12.25v2M1.75 8h2M12.25 8h2M3.6 3.6l1.4 1.4M11 11l1.4 1.4M3.6 12.4 5 11M11 5l1.4-1.4" />
    </Svg>
  );
}

export function DoctorIcon() {
  return (
    <Svg size={20}>
      <path d="M1.75 8.5h3l1.5-3.5 2.5 6.5 1.75-3h3.75" />
    </Svg>
  );
}

// ProgressRing shows how far a run is; the words are next to it.
export function ProgressRing({
  value,
  running,
}: {
  value: number;
  running: boolean;
}) {
  const radius = 5.5;
  const length = 2 * Math.PI * radius;
  const filled = Math.min(Math.max(value, 0), 1) * length;
  return (
    <svg
      className={running ? "icon ring is-running" : "icon ring"}
      viewBox="0 0 16 16"
      width="16"
      height="16"
      aria-hidden="true"
      focusable="false"
    >
      <circle
        className="ring-track"
        cx="8"
        cy="8"
        r={radius}
        fill="none"
        strokeWidth="2"
      />
      <circle
        className="ring-value"
        cx="8"
        cy="8"
        r={radius}
        fill="none"
        strokeWidth="2"
        strokeLinecap="round"
        strokeDasharray={`${filled} ${length}`}
        transform="rotate(-90 8 8)"
      />
    </svg>
  );
}

// MarkOutline is the brand mark drawn in thin outlines, for empty states.
export function MarkOutline() {
  return (
    <svg
      className="mark-outline"
      viewBox="196 381 868 576"
      width="84"
      height="56"
      strokeWidth="1.5"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      <path
        vectorEffect="non-scaling-stroke"
        d="M285,393 L975,393 L1035,445 L1035,468 L905,612 L885,612 L832,532 L818,530 L442,530 L428,532 L375,612 L355,612 L225,468 L225,445 Z"
      />
      <path
        vectorEffect="non-scaling-stroke"
        d="M368,640 L535,640 L425,935 L405,945 L225,945 L208,925 Z"
      />
      <path
        className="is-run"
        vectorEffect="non-scaling-stroke"
        d="M892,640 L725,640 L835,935 L855,945 L1035,945 L1052,925 Z"
      />
    </svg>
  );
}

const stateWords: Record<RowState, string> = {
  ok: "OK",
  optional: "Optional",
  attention: "Needs attention",
  fail: "Problem",
};

// StateIcon marks a status row; the word is there for screen readers.
export function StateIcon({ state }: { state: RowState }) {
  const icon =
    state === "ok" ? (
      <CheckIcon />
    ) : state === "fail" ? (
      <CrossIcon />
    ) : state === "attention" ? (
      <AlertIcon />
    ) : (
      <DashIcon />
    );
  return (
    <span className={`state state-${state}`}>
      {icon}
      <span className="visually-hidden">{stateWords[state] ?? state}</span>
    </span>
  );
}
