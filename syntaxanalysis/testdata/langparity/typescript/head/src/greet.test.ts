import { test } from "node:test";
import assert from "node:assert/strict";
import { greet } from "./greet";

test("greet", () => {
  assert.equal(greet("Ada"), "Hello, Ada");
});
