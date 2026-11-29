"use strict";

// The window's own page. It can only list the recent repositories, pick a
// folder and open a recent one; the app starts trestle ui and shows it.
const invoke = window.__TAURI_INTERNALS__.invoke;
const element = (id) => document.getElementById(id);

function setBusy(text) {
  element("status").textContent = text;
  for (const button of document.querySelectorAll("button")) button.disabled = text !== "";
}

function showProblem(problem) {
  const box = element("problem");
  if (!problem) {
    box.hidden = true;
    return;
  }
  // A string comes from Tauri itself, for example when a command is refused.
  if (typeof problem === "string") problem = { title: problem, detail: "", next: "", command: "" };
  element("problem-title").textContent = problem.title;
  element("problem-detail").textContent = problem.detail;
  element("problem-detail").hidden = !problem.detail;
  element("problem-next").textContent = problem.next;
  element("problem-command").textContent = problem.command;
  element("problem-command").hidden = !problem.command;
  box.hidden = false;
}

function folderName(path) {
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : path;
}

async function run(text, call) {
  showProblem(null);
  setBusy(text);
  try {
    await call();
  } catch (problem) {
    showProblem(problem);
    await load();
  } finally {
    setBusy("");
  }
}

function renderRecent(paths) {
  const list = element("recent");
  list.replaceChildren();
  for (const path of paths) {
    const button = document.createElement("button");
    button.type = "button";
    const name = document.createElement("span");
    name.className = "name";
    name.textContent = folderName(path);
    const full = document.createElement("span");
    full.className = "path";
    full.textContent = path;
    button.append(name, full);
    button.addEventListener("click", () => run("Starting trestle ui in " + path + "...", () => invoke("open_recent", { path })));
    const item = document.createElement("li");
    item.append(button);
    list.append(item);
  }
  element("recent-section").hidden = paths.length === 0;
}

async function load() {
  const state = await invoke("list_recent");
  renderRecent(state.recent);
  if (state.notice) showProblem(state.notice);
}

element("choose").addEventListener("click", () => run("Choose a folder. trestle ui starts in it once you do.",() => invoke("pick_folder")));
load().catch(showProblem);
