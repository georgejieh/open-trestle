mod text;

use crate::text::clean;

const PREFIX: &str = "Hello, ";

/// Returns a greeting for name.
pub fn greet(name: &str) -> String {
    let mut greeting = String::from(PREFIX);
    greeting.push_str(clean(name));
    greeting
}

/// Returns a parting line for name.
pub fn farewell(name: &str) -> String {
    let mut line = String::from("Goodbye, ");
    line.push_str(clean(name));
    line
}
