// The JSON the yu ui server sends, as internal/reviewapp defines it.
// Every string in it is model output or repository text: it is shown as
// plain text only.

export type RowState = "ok" | "optional" | "attention" | "fail";

export interface Row {
  label: string;
  value: string;
  state: RowState;
  next?: string[];
}

export interface Section {
  title: string;
  rows: Row[];
}

export interface Finding {
  rank: number;
  identity: string;
  // key is the tracked finding key, which survives later reviews.
  key?: string;
  severity: "critical" | "high" | "medium" | "low" | "hint";
  title: string;
  claim: string;
  category?: string;
  fix?: string;
  path: string;
  side: "head" | "base";
  start_line: number;
  end_line: number;
  head_line?: number;
  pre_existing?: boolean;
  unproven_origin?: boolean;
  blocking: boolean;
  // ignored is set for a finding you ignored, with your reason, which shows
  // as plain text. An ignored finding never blocks.
  ignored?: boolean;
  ignore_reason?: string;
  // resembles_ignored is the key of a finding you ignored that this one is
  // close to, but not close enough for the ignore to hold.
  resembles_ignored?: string;
  reviewers?: string[];
  also_reported_as?: string[];
  // severity_note says that the host changed the checker's level, from what
  // to what and why; severity is then the host's level. proposed_severity is
  // the finder's level and severity_reason the checker's reason, model text
  // that shows as plain text. All are absent in older records.
  severity_note?: string;
  proposed_severity?: "critical" | "high" | "medium" | "low";
  severity_reason?: string;
}

export interface Regression {
  check: string;
  test: string;
}

export interface ModelCheck {
  finding: string;
  status: string;
  path: string;
  content: string;
  tests: string[];
}

export interface Review {
  status: string;
  ci: string;
  finished: boolean;
  failure?: string;
  failure_hint?: string;
  base: string;
  head: string;
  branch?: string;
  reviewers?: string[];
  unfinished?: string[];
  findings: Finding[];
  regressions?: Regression[];
  model_checks?: ModelCheck[];
  omitted?: number;
  excluded?: ExcludedFile[];
  excluded_not_listed?: number;
  cost_micro_usd: number;
  cost_known: boolean;
  note?: string;
  // risk and reading_order are absent in reviews kept before them.
  risk?: Risk;
  reading_order?: string[];
  reading_order_more?: number;
  // since, carried, carried_not_listed and recheck are set for a review of
  // the commits since your last review of the branch; recheck is one line on
  // the checker's second look at the carried findings whose lines changed.
  since?: string;
  carried?: CarriedFinding[];
  carried_not_listed?: number;
  recheck?: string;
}

// CarriedFinding is a finding carried from your last review of the branch.
// Open and not rechecked ones count as if the review had found them; one no
// longer found does not, and is never proven fixed.
export interface CarriedFinding {
  key: string;
  severity: Finding["severity"];
  category?: string;
  title: string;
  path: string;
  start_line: number;
  end_line: number;
  pre_existing: boolean;
  state: "open" | "ignored" | "not_rechecked" | "no_longer_found";
}

// Risk says how carefully to read a change; summary gives every reason.
export interface Risk {
  level: "low" | "medium" | "high" | "critical";
  summary: string;
}

export interface ExcludedFile {
  path: string;
  glob: string;
}

export interface HistoryRecord {
  id: string;
  recorded_at: string;
  review: Review;
  discussions?: Discussion[];
}

export interface DiscussionRequest {
  record_id: string;
  finding: string;
  message: string;
  recheck?: boolean;
}

export interface LearningRequest {
  record_id: string;
  finding: string;
  text: string;
  paths: string[];
}

// Learning is a note kept for later reviews; paths empty or null means every
// file.
export interface Learning {
  id: string;
  text: string;
  paths: string[] | null;
  created_at: string;
  from?: { record: string; key: string };
  enabled: boolean;
}

export interface DiscussionTurn {
  at: string;
  message: string;
  recheck?: boolean;
  answer: string;
  verdict: "stands" | "withdrawn" | "unclear";
  cost_micro_usd: number;
  cost_known: boolean;
}

export interface Discussion {
  finding: string;
  withdrawn?: boolean;
  turns: DiscussionTurn[];
}

// A result may carry both a turn and a problem: the checker answered, but
// the answer was not kept.
export interface DiscussionResult {
  code: number;
  problem?: string;
  hint?: string;
  turn?: DiscussionTurn;
  discussion?: Discussion;
  notices?: string[];
}

// Turn is a message of this session: on its way to the checker until it has
// a result.
export interface Turn {
  id: string;
  request: DiscussionRequest;
  started_at: string;
  stopping?: boolean;
  result?: DiscussionResult;
}

// KeySpending is what one API key spent of its limit in the period; only
// label, state and next count when there is a problem.
export interface KeySpending {
  label: string;
  period: "week" | "month" | "year" | "";
  spent: string;
  limit?: string;
  percent: number;
  alerts?: string;
  state: RowState;
  unreported?: number;
  problem?: string;
  next: string;
}

export type ReviewKind =
  "since_last" | "branch" | "last_commit" | "uncommitted" | "commits";

// KindChoice is one kind of review; reason says why it cannot run now.
export interface KindChoice {
  kind: ReviewKind;
  available: boolean;
  summary?: string;
  reason?: string;
}

// ReviewChoice is what a review would cover: auto is the kind chosen when
// none is asked for, with its summary and reason, or absent with problem
// saying why no review can run.
export interface ReviewChoice {
  auto?: ReviewKind;
  summary?: string;
  reason?: string;
  problem?: string;
  kinds: KindChoice[];
}

export interface Home {
  title: string;
  ready: boolean;
  checks?: "allowed" | "denied" | "";
  change?: string;
  review_choice?: ReviewChoice;
  rows: Row[];
  spending?: KeySpending[];
  history: HistoryRecord[];
  // ignores are the findings you ignore now, newest first; ignores_not_listed
  // counts those past the bound.
  ignores?: TrackedIgnore[];
  ignores_not_listed?: number;
}

// TrackedIgnore is a finding you ignored, where a review last reported it,
// and your reason, which shows as plain text.
export interface TrackedIgnore {
  key: string;
  severity: Finding["severity"];
  title: string;
  path: string;
  start_line: number;
  end_line: number;
  ignored_at: string;
  ignored_severity: Finding["severity"];
  reason: string;
}

export type EventKind =
  | "stage"
  | "stage_done"
  | "reviewers"
  | "reviewer_started"
  | "reviewer_done"
  | "request"
  | "notice";

export interface ReviewEvent {
  kind: EventKind;
  at: string;
  stage?: string;
  reviewer?: string;
  request?: "finder" | "checker" | "model";
  retry?: boolean;
  total?: number;
  seconds?: number;
  text?: string;
}

export interface Result {
  code: number;
  record_id?: string;
  problem?: string;
  hint?: string;
  review?: Review;
}

export interface EventsPage {
  events: ReviewEvent[];
  next: number;
  done: boolean;
  result?: Result;
}

// ReviewRequest leaves out kind for the automatic choice; base and head are
// only for a review of two commits.
export interface ReviewRequest {
  kind?: ReviewKind;
  base?: string;
  head?: string;
  checks: "run" | "skip";
  model_checks: boolean;
  note?: string;
}

// SetupState is a setup session, the steps of yu init as a form. A key's
// text is never in it.
export interface SetupState {
  session: string;
  revision: number;
  phase: "opening" | "choose" | "steps" | "saved" | "blocked";
  busy?: boolean;
  step: number;
  repository: string;
  folder?: string;
  problem?: SetupProblem;
  notice?: SetupNote;
  changes?: SetupChange[];
  scanner?: SetupProblem;
  providers?: SetupProvider[];
  provider?: string;
  // current is the provider of the saved setup.
  current?: string;
  routes?: { value: string; label: string }[];
  route?: string;
  hint?: SetupProblem;
  destination?: string;
  servers?: SetupServer[];
  key?: SetupKey;
  questions?: SetupQuestion[];
  notes?: SetupNote[];
  finder?: SetupModel[];
  checker?: SetupModel[];
  // same_models leaves checker out: its models are the finder's.
  same_models?: boolean;
  rule?: string;
  finder_facts?: string[];
  checker_facts?: string[];
  signin?: SetupSignin;
  chatgpt?: SetupChatGPT;
  spending?: { about: string; unset?: string };
  sandbox?: string;
  summary?: Row[];
  declarations?: { title: string; facts: string[]; doc: string }[];
  probe?: string;
  saved?: SetupSaved;
}

export interface SetupProblem {
  text: string;
  commands?: string[];
  again?: boolean;
}

export interface SetupNote {
  step?: number;
  text: string;
  warning?: boolean;
}

export interface SetupChange {
  setting: "route" | "key" | "spending" | "checks";
  label: string;
  value: string;
  question?: string;
  proposed?: string;
}

export interface SetupProvider {
  key: string;
  name: string;
  about: string;
  detail: string;
}

// SetupSignin says what the sign-in check sends, and how the last check of
// the chosen finder model went.
export interface SetupSignin {
  about: string;
  result?: string;
  ok?: boolean;
  commands?: string[];
}

// SetupChatGPT is the ChatGPT sign-in of a setup on a ChatGPT plan. It names
// accounts by their tag, and holds no token, code or client ID.
export interface SetupChatGPT {
  status:
    | "signed-out"
    | "pending"
    | "signed-in"
    | "failed"
    | "canceled"
    | "timed-out";
  // open is the one-time address on this machine that leads to OpenAI's
  // sign-in page while the sign-in is pending.
  open?: string;
  // account is the tag of the account the setup uses.
  account?: string;
  // accounts are the other accounts saved on this machine.
  accounts?: { tag: string; ready?: boolean }[];
  message?: string;
  // usage is the page where the plan's usage is managed.
  usage: string;
}

export interface SetupServer {
  name: string;
  endpoint: string;
  models: number;
}

// SetupKey says where the provider's key is, never what it is: set when one
// was found, entered with the length of one typed for this setup and ending
// with its last four characters.
export interface SetupKey {
  variable: string;
  provider: string;
  set?: string;
  entered?: number;
  ending?: string;
  checked?: string;
  warning?: boolean;
  problem?: string;
  // unusable says why a saved key cannot be used.
  unusable?: string;
  saves: string;
  later: string;
}

export interface SetupQuestion {
  step: number;
  name: string;
  kind: "text" | "yesno" | "evidence";
  group?: string;
  label: string;
  value: string;
  proposed?: string;
  missing?: boolean;
  problem?: string;
  fetched?: string;
  fetched_from?: string;
  fetched_bytes?: number;
}

export interface SetupModel {
  id: string;
  family?: string;
  price?: string;
  notes?: string[];
}

export interface SetupSaved {
  ready: boolean;
  folder: string;
  summary: string;
  rows: Row[] | null;
  checks: Row[] | null;
}
