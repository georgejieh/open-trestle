/// Trims spaces from value.
pub fn clean(value: &str) -> &str {
    let trimmed = value.trim();
    if trimmed.is_empty() {
        return "guest";
    }
    trimmed
}
