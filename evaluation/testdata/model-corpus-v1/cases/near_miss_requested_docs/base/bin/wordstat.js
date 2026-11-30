#!/usr/bin/env node
"use strict";

const { main } = require("../src/stats");

let input = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", (chunk) => {
  input += chunk;
});
process.stdin.on("end", () => {
  console.log(main(process.argv.slice(2), input));
});
