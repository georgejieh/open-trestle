from text import clean

PREFIX = "Hello, "


def greet(name, excited=False):
    suffix = "!" if excited else ""
    return PREFIX + clean(name) + suffix


def shout(name):
    return clean(name).upper()
