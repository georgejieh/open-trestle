import { clean } from "./text.js";

const PREFIX = "Hello, ";

export function greet(name, excited = false) {
  return PREFIX + clean(name) + (excited ? "!" : "");
}

export function shout(name) {
  return clean(name).toUpperCase();
}
