/// Lower-cases `title` and joins its alphanumeric runs with single hyphens,
/// so "Hello, World!" becomes "hello-world".
pub fn slugify(title: &str) -> String {
    title
        .split(|c: char| !c.is_alphanumeric())
        .filter(|part| !part.is_empty())
        .map(str::to_lowercase)
        .collect::<Vec<_>>()
        .join("-")
}
