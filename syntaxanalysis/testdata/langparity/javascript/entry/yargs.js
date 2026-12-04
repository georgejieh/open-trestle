import yargs from "yargs";
import { hideBin } from "yargs/helpers";

yargs(hideBin(process.argv))
  .command("serve [port]", "start the server", () => {}, serve)
  .parse();
