public struct Greeter {
    public init() {}

    public func greet(_ name: String, excited: Bool) -> String {
        return "Hello, " + clean(name) + (excited ? "!" : "")
    }

    public func shout(_ name: String) -> String {
        return clean(name).uppercased()
    }
}
