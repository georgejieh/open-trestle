import yargs from "yargs";

export const cli = yargs(process.argv.slice(2)).command("init", "create a config file");
