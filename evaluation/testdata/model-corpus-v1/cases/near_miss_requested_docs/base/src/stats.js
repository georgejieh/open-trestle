"use strict";

function countWords(text) {
  const lines = text.split("\n");
  if (lines[lines.length - 1] === "") {
    lines.pop();
  }
  const words = text.split(/\s+/).filter(Boolean);
  return { lines: lines.length, words: words.length, chars: text.length };
}

function formatStats(stats) {
  return `${stats.lines} lines, ${stats.words} words, ${stats.chars} characters`;
}

function main(argv, input) {
  return formatStats(countWords(input));
}

module.exports = { countWords, formatStats, main };
