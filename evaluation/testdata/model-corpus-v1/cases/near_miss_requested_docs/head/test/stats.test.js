"use strict";

const assert = require("node:assert");
const test = require("node:test");
const { main } = require("../src/stats");

test("--json prints the counts as one object", () => {
  assert.deepStrictEqual(JSON.parse(main(["--json"], "a b\nc\n")), { lines: 2, words: 3, chars: 6 });
});

test("without --json the summary is text", () => {
  assert.strictEqual(main([], "a b\nc\n"), "2 lines, 3 words, 6 characters");
});
