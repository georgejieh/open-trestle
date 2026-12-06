import picocli.CommandLine;
import picocli.CommandLine.Command;

@Command(name = "checksum", mixinStandardHelpOptions = true)
public class CheckSum implements Runnable {
    @Command(name = "verify")
    int verify() {
        return 0;
    }

    @Command(name = NAMES.EXPORT)
    int export() {
        return 0;
    }

    @Command
    int list() {
        return 0;
    }

    public void run() {}

    public static void main(String[] args) {
        System.exit(new CommandLine(new CheckSum()).execute(args));
    }
}
