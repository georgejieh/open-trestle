mod text;

use crate::text::clean;

const PREFIX: &str = "Hello, ";

/// Returns a greeting for name, with an exclamation mark when excited.
pub fn greet(name: &str, excited: bool) -> String {
    let mut greeting = String::from(PREFIX);
    greeting.push_str(clean(name));
    if excited {
        greeting.push('!');
    }
    greeting
}

/// Returns name in capitals.
pub fn shout(name: &str) -> String {
    clean(name).to_uppercase()
}
