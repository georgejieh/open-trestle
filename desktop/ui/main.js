"use strict";

// The window's own page. It can only list the recent repositories, pick a
// folder and open a recent one; the app starts trestle ui and shows it.
const invoke = window.__TAURI_INTERNALS__.invoke;
const element = (id) => document.getElementById(id);
const choose = element("choose");
const list = element("recent");

let busy = false;
// Goes back to the app with each request to open a repository.
let visit = 0;

function setBusy(text) {
  busy = text !== "";
  element("status").textContent = text;
  document.body.classList.toggle("is-busy", busy);
  // aria-disabled, so a control that was just used keeps the focus.
  for (const button of document.querySelectorAll(".picker button")) {
    if (busy) button.setAttribute("aria-disabled", "true");
    else button.removeAttribute("aria-disabled");
  }
}

function showProblem(problem) {
  element("problem").hidden = !problem;
  if (!problem) return;
  // A string comes from Tauri itself, for example when a command is refused.
  if (typeof problem === "string") problem = { title: problem };
  element("problem-title").textContent = problem.title;
  element("problem-detail").textContent = problem.detail ?? "";
  element("problem-detail").hidden = !problem.detail;
  element("problem-next").textContent = problem.next ?? "";
  element("problem-next").hidden = !problem.next;
  element("problem-code").textContent = problem.command ?? "";
  element("problem-command").hidden = !problem.command;
  element("problem-copy").firstElementChild.textContent = "Copy";
}

async function run(text, call, row) {
  if (busy) return;
  showProblem(null);
  row?.classList.add("is-opening");
  setBusy(text);
  try {
    await call();
  } catch (problem) {
    // The folder may have left the list, so the row may be gone.
    const path = row?.dataset.path;
    await load().catch(() => {});
    showProblem(problem);
    (rowFor(path) ?? choose).focus();
  } finally {
    row?.classList.remove("is-opening");
    setBusy("");
  }
}

const rows = () => [...list.querySelectorAll(".recent-open")];
const rowFor = (path) => rows().find((open) => open.parentElement.dataset.path === path);

async function remove(path) {
  if (busy) return;
  const index = rows().indexOf(rowFor(path));
  try {
    render((await invoke("list_recent", { forget: path })).recent);
  } catch (problem) {
    showProblem(problem);
    return;
  }
  (rows()[Math.min(index, rows().length - 1)] ?? choose).focus();
}

function render(entries) {
  list.replaceChildren();
  for (const { path, name, place } of entries) {
    const row = element("row").content.firstElementChild.cloneNode(true);
    row.dataset.path = path;
    row.querySelector(".recent-name").textContent = name;
    row.querySelector(".recent-place").textContent = place;
    const open = row.querySelector(".recent-open");
    open.addEventListener("click", () => run(`Opening ${name}`, () => invoke("open_recent", { path, visit }), row));
    const cross = row.querySelector(".recent-remove");
    cross.setAttribute("aria-label", `Remove ${name} from the list`);
    cross.title = "Remove from the list";
    cross.addEventListener("click", () => remove(path));
    list.append(row);
  }
  list.hidden = entries.length === 0;
  element("empty").hidden = entries.length !== 0;
}

async function load() {
  const state = await invoke("list_recent");
  visit = state.visit;
  render(state.recent);
  if (state.notice) showProblem(state.notice);
}

// The arrow keys move between the repositories, Delete removes one.
list.addEventListener("keydown", (event) => {
  const all = rows();
  const row = event.target.closest(".recent-row");
  const index = all.findIndex((open) => open.parentElement === row);
  const next = { ArrowDown: index + 1, ArrowUp: index - 1, Home: 0, End: all.length - 1 }[event.key];
  if (next !== undefined) {
    all[Math.max(0, Math.min(next, all.length - 1))].focus();
    event.preventDefault();
  } else if (event.key === "Delete") {
    remove(row.dataset.path);
    event.preventDefault();
  }
});

element("problem-copy").addEventListener("click", async () => {
  const said = element("problem-copy").firstElementChild;
  try {
    await navigator.clipboard.writeText(element("problem-code").textContent);
    said.textContent = "Copied";
  } catch {
    getSelection().selectAllChildren(element("problem-code"));
    said.textContent = "Selected";
  }
});

choose.addEventListener("click", () =>
  run("Choose a folder in the window that opened.", () => invoke("pick_folder", { visit })),
);
load().catch(showProblem);
