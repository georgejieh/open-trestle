import { clean } from "./text";

const PREFIX = "Hello, ";

export function greet(name: string, excited = false): string {
  return PREFIX + clean(name) + (excited ? "!" : "");
}

export function shout(name: string): string {
  return clean(name).toUpperCase();
}
