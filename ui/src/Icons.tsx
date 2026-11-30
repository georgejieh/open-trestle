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

// Mark is the app icon's trestle (desktop/icons/icon-small.svg) in one colour.
export function Mark() {
  return (
    <svg
      className="brand-mark"
      viewBox="60 77 392 392"
      width="18"
      height="18"
      fill="none"
      stroke="currentColor"
      strokeWidth="44"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      <path d="M92 158H420M204 158 138 388M308 158 374 388M172 274H340" />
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

// Trestle is a line drawing of a trestle bridge, for empty states.
export function Trestle() {
  return (
    <svg
      className="illustration"
      viewBox="0 0 120 56"
      width="120"
      height="56"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      <path d="M4 14h112" />
      <path d="M4 18h112" />
      <path d="M16 18v34M44 18v34M76 18v34M104 18v34" />
      <path d="M16 18 44 52M44 18 16 52M44 18l32 34M76 18 44 52M76 18l28 34M104 18 76 52" />
      <path d="M16 35h28M44 35h32M76 35h28" />
      <path d="M2 52h116" />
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
