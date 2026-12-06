import ArgumentParser

@main
struct Repeat: ParsableCommand {
    @Argument var phrase: String

    mutating func run() throws {
        print(phrase)
    }
}

struct Sync: AsyncParsableCommand {
    static let configuration = CommandConfiguration(commandName: "sync")
}
