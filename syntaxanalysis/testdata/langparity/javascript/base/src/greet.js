import { clean } from "./text.js";

const PREFIX = "Hello, ";

export function greet(name) {
  return PREFIX + clean(name);
}

export function farewell(name) {
  return "Goodbye, " + clean(name);
}
