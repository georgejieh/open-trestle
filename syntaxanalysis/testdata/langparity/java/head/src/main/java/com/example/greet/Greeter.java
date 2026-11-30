package com.example.greet;

import com.example.greet.text.Text;

public class Greeter {
    private static final String PREFIX = "Hello, ";

    public String greet(String name, boolean excited) {
        return PREFIX + Text.clean(name) + (excited ? "!" : "");
    }

    public String shout(String name) {
        return Text.clean(name).toUpperCase();
    }
}
