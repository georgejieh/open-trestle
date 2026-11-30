"""Price helpers for the checkout."""


def _round_cents(value):
    # Scale to cents, round half up, and scale back.
    return int(value * 100 + 0.5) / 100


def apply_discount(price, percent):
    """Returns price reduced by percent, rounded to cents."""
    if not 0 <= percent <= 100:
        raise ValueError("percent must be between 0 and 100")
    return _round_cents(price * (100 - percent) / 100)
