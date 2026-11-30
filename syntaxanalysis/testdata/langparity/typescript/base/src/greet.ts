import { clean } from "./text";

const PREFIX = "Hello, ";

export function greet(name: string): string {
  return PREFIX + clean(name);
}

export function farewell(name: string): string {
  return "Goodbye, " + clean(name);
}
