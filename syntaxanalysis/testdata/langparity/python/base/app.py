from text import clean

PREFIX = "Hello, "


def greet(name):
    return PREFIX + clean(name)


def farewell(name):
    return "Goodbye, " + clean(name)
