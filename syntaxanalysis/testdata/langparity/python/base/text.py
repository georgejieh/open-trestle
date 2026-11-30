def clean(value):
    value = value.strip()
    if not value:
        return "guest"
    return value
