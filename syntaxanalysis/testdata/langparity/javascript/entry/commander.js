const { program } = require("commander");

program
  .command("clone <source> [destination]")
  .description("clone a repository")
  .action(clone);

program.command(commandName).action(run);

program.parse();
