import Foundation

func clean(_ value: String) -> String {
    let trimmed = value.trimmingCharacters(in: .whitespaces)
    return trimmed
}
