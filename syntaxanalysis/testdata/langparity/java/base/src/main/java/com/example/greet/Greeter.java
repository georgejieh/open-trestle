package com.example.greet;

import com.example.greet.text.Text;

public class Greeter {
    private static final String PREFIX = "Hello, ";

    public String greet(String name) {
        return PREFIX + Text.clean(name);
    }

    public String farewell(String name) {
        return "Goodbye, " + Text.clean(name);
    }
}
