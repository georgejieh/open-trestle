import { Command } from "commander";

const program = new Command();

program.command("build").action(() => {});
program.command("deploy <target>").action(deploy);
