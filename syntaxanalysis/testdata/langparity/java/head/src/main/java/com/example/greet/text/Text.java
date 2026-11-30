package com.example.greet.text;

public final class Text {
    private Text() {
    }

    public static String clean(String value) {
        String trimmed = value.trim();
        return trimmed;
    }
}
