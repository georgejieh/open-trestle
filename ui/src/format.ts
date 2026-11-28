import type { Finding, Review } from "./types";

export type Tone = "high" | "medium" | "ok" | "muted";

// outcome words a review's result in a few words, as the terminal app does.
export function outcome(review: Review): { text: string; tone: Tone } {
  const findings = review.findings.length;
  const regressions = review.regressions?.length ?? 0;
  if (review.status === "findings" && review.ci === "blocked") {
    return { text: `${findings} confirmed`, tone: "high" };
  }
  if (review.status === "findings") {
    return { text: `${findings} advisory`, tone: "medium" };
  }
  if (review.status === "no_candidates" && regressions > 0) {
    return {
      text: `${regressions} ${regressions === 1 ? "regression" : "regressions"}`,
      tone: "high",
    };
  }
  if (review.status === "no_candidates") {
    return { text: "Nothing found", tone: "ok" };
  }
  const words = review.status.replaceAll("_", " ");
  return {
    text: words.charAt(0).toUpperCase() + words.slice(1),
    tone: "muted",
  };
}

export function cost(review: Review): string {
  if (!review.cost_known) {
    return "";
  }
  return `$${(review.cost_micro_usd / 1e6).toFixed(2)}`;
}

export function shortCommit(commit: string): string {
  return commit.length > 7 ? commit.slice(0, 7) : commit;
}

const months = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
];

function two(value: number): string {
  return String(value).padStart(2, "0");
}

// recordedWhen is "Today 09:12", "Yesterday 17:40" or "Nov 25 17:40".
export function recordedWhen(at: string, now = new Date()): string {
  const when = new Date(at);
  if (Number.isNaN(when.getTime())) {
    return "";
  }
  const time = `${two(when.getHours())}:${two(when.getMinutes())}`;
  const day = (date: Date) =>
    new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
  const days = Math.round((day(now) - day(when)) / 86_400_000);
  if (days === 0) {
    return `Today ${time}`;
  }
  if (days === 1) {
    return `Yesterday ${time}`;
  }
  const date = `${months[when.getMonth()]} ${when.getDate()}`;
  if (when.getFullYear() !== now.getFullYear()) {
    return `${date}, ${when.getFullYear()}`;
  }
  return `${date} ${time}`;
}

// duration is "42s", "1m 48s" or "1h 2m".
export function duration(seconds: number): string {
  if (seconds < 1) {
    return "<1s";
  }
  const whole = Math.round(seconds);
  const hours = Math.floor(whole / 3600);
  const minutes = Math.floor((whole % 3600) / 60);
  const rest = whole % 60;
  if (hours > 0) {
    return `${hours}h ${minutes}m`;
  }
  if (minutes > 0) {
    return `${minutes}m ${rest}s`;
  }
  return `${rest}s`;
}

export function lastLine(finding: Finding): number {
  return Math.max(finding.end_line, finding.start_line);
}

export function location(finding: Finding): string {
  let where = `${finding.path}:${finding.start_line}`;
  if (lastLine(finding) > finding.start_line) {
    where += `-${lastLine(finding)}`;
  }
  return where;
}

export function origin(finding: Finding): string {
  if (finding.pre_existing) {
    return "already there before this change";
  }
  if (finding.unproven_origin) {
    return "on unchanged lines the change may affect";
  }
  return "introduced by this change";
}

export function joinNames(names: string[]): string {
  if (names.length <= 1) {
    return names.join("");
  }
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

export function proofText(status: string): string {
  if (status === "fails_on_head") {
    return "does not build on base and fails on head";
  }
  return "passes on base and fails on head";
}

export function severityLabel(finding: Finding): string {
  const label = finding.severity.toUpperCase();
  return finding.blocking ? label : `${label} · ADVISORY`;
}

// commitOf is the commit a finding's lines belong to.
export function commitOf(review: Review, finding: Finding): string {
  return finding.side === "base" ? review.base : review.head;
}

export function plural(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`;
}
