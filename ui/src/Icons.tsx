import type { ReactNode } from "react";
import type { RowState } from "./types";

function Svg({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <svg
      className={className ? `icon ${className}` : "icon"}
      viewBox="0 0 16 16"
      width="16"
      height="16"
      aria-hidden="true"
      focusable="false"
    >
      {children}
    </svg>
  );
}

export function Diamond() {
  return (
    <svg
      className="brand-mark"
      viewBox="0 0 16 16"
      width="14"
      height="14"
      aria-hidden="true"
      focusable="false"
    >
      <path d="M8 1 15 8 8 15 1 8Z" fill="currentColor" />
    </svg>
  );
}

export function CheckIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path
        d="m3 8.5 3 3 7-7"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </Svg>
  );
}

export function CrossIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path
        d="m4 4 8 8M12 4l-8 8"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
      />
    </Svg>
  );
}

export function AlertIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path
        d="M8 3v6"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <circle cx="8" cy="12.5" r="1.25" fill="currentColor" />
    </Svg>
  );
}

export function DashIcon({ className }: { className?: string }) {
  return (
    <Svg className={className}>
      <path
        d="M4 8h8"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
      />
    </Svg>
  );
}

export function RunningIcon() {
  return (
    <Svg className="spin">
      <circle
        cx="8"
        cy="8"
        r="5.5"
        fill="none"
        stroke="currentColor"
        strokeOpacity="0.25"
        strokeWidth="2"
      />
      <path
        d="M8 2.5a5.5 5.5 0 0 1 5.5 5.5"
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
      />
    </Svg>
  );
}

export function ArrowLeftIcon() {
  return (
    <Svg>
      <path
        d="M13 8H3m4-4L3 8l4 4"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </Svg>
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
