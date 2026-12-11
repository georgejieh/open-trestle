import type { Finding, Home, Review, Row, Section } from "./types";

// problemCount counts the doctor rows that fail.
export function problemCount(sections: Section[]): number {
  return sections.reduce(
    (count, section) =>
      count + section.rows.filter((row) => row.state === "fail").length,
    0,
  );
}

export type Tone = "high" | "medium" | "ok" | "muted";

export interface Verdict {
  word: string;
  detail: string;
  tone: Tone;
}

// severityName is the one name of a severity, in the list, the detail and
// the filters.
export function severityName(severity: Finding["severity"]): string {
  return severity.charAt(0).toUpperCase() + severity.slice(1);
}

function problems(findings: Finding[]): string {
  const first = findings[0]?.severity;
  if (first === "hint" && findings.every((item) => item.severity === first)) {
    return plural(findings.length, "hint", "hints");
  }
  if (first && findings.every((item) => item.severity === first)) {
    return plural(findings.length, `${first} problem`, `${first} problems`);
  }
  return plural(findings.length, "problem", "problems");
}

// verdict words a review's result: a word such as Blocked and the counts
// behind it.
export function verdict(review: Review): Verdict {
  const blocking = review.findings.filter((item) => item.blocking).length;
  const regressions = review.regressions?.length ?? 0;
  const regressionText = plural(
    regressions,
    "test regression",
    "test regressions",
  );
  const flagged =
    review.status === "findings" ||
    (review.status === "no_candidates" && regressions > 0);
  if (flagged && review.ci === "blocked") {
    return {
      word: "Blocked",
      detail:
        blocking > 0
          ? plural(blocking, "confirmed problem", "confirmed problems")
          : regressionText,
      tone: "high",
    };
  }
  if (review.status === "findings") {
    return {
      word: "Advisory",
      detail: problems(review.findings),
      tone: "medium",
    };
  }
  if (review.status === "no_candidates" && regressions > 0) {
    return { word: "Regressions", detail: regressionText, tone: "high" };
  }
  if (review.status === "no_candidates") {
    return { word: "Nothing confirmed", detail: "", tone: "ok" };
  }
  const words = review.status.replaceAll("_", " ");
  return {
    word: words.charAt(0).toUpperCase() + words.slice(1),
    detail: "",
    tone: "muted",
  };
}

export function verdictLine(result: Verdict): string {
  return result.detail === ""
    ? result.word
    : `${result.word}: ${result.detail}`;
}

// splitChange turns "fix/rounding → main · 3 commits · ..." into the branch
// and the rest.
export function splitChange(change: string): [string, string] {
  const [first = "", ...rest] = change.split(" · ");
  return [first, rest.join(" · ")];
}

// homeHeading is the home screen's heading and the line below it. With a
// change to review that is the branch and its base; with no setup, nothing to
// review or no branch checked out it is the repository and its branch.
export function homeHeading(home: Home): [string, string] {
  if (home.ready && !home.change) {
    return ["No change found", ""];
  }
  const [range, detail] = splitChange(home.change ?? "");
  const [branch = "", base] = range.split(" → ");
  const empty = /^0 commits\b/.test(detail);
  if (home.ready && base !== undefined && !empty) {
    return [range, detail];
  }
  const repository = home.title.split(/[\\/]/).pop() ?? "";
  const names = [repository, base === undefined ? "" : branch];
  return [names.filter((name) => name !== "").join(" · "), empty ? "" : detail];
}

// setupCommand sets a repository up.
export const setupCommand = "yu init";

// withoutSetup is rows without the setup command, for a screen that already
// shows it.
export function withoutSetup(rows: Row[]): Row[] {
  return rows.map((row) => ({
    ...row,
    next: row.next?.filter((command) => command !== setupCommand),
  }));
}

// modifierName is the name of the key that goes with shortcuts: Cmd on a
// Mac, Ctrl elsewhere.
export function modifierName(): string {
  const platform =
    (navigator as Navigator & { userAgentData?: { platform?: string } })
      .userAgentData?.platform ??
    navigator.platform ??
    "";
  return /mac|iphone|ipad/i.test(platform) ? "Cmd" : "Ctrl";
}

export function cost(review: Review): string {
  if (!review.cost_known) {
    return "";
  }
  return `$${(review.cost_micro_usd / 1e6).toFixed(2)}`;
}

// sentence starts text with a capital letter.
export function sentence(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1);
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

// proofBase is what a model-written test did on the base commit; on head it
// fails.
export function proofBase(status: string): string {
  return status === "fails_on_head" ? "Does not build" : "Passes";
}

// commitOf is the commit a finding's lines belong to.
export function commitOf(review: Review, finding: Finding): string {
  return finding.side === "base" ? review.base : review.head;
}

export function plural(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`;
}

// fileGlob is the glob that matches path alone: each character a glob gives a
// meaning to goes in brackets.
export function fileGlob(path: string): string {
  return path.replace(/[*?[]/g, (character) => `[${character}]`);
}

// learningScope names the files a learning applies to.
export function learningScope(paths: string[] | null): string {
  return paths && paths.length > 0 ? paths.join(", ") : "the whole repository";
}
