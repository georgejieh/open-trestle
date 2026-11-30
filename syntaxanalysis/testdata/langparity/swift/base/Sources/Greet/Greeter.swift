public struct Greeter {
    public init() {}

    public func greet(_ name: String) -> String {
        return "Hello, " + clean(name)
    }

    public func farewell(_ name: String) -> String {
        return "Goodbye, " + clean(name)
    }
}
