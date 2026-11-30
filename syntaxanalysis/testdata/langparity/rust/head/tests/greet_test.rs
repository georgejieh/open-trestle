use greet::greet;

#[test]
fn greets_by_name() {
    assert_eq!(greet("Ada", false), "Hello, Ada");
}
