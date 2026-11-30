"""Cart totals."""

from pricing import apply_discount


def total(lines, percent=0):
    """Returns the discounted sum of (price, quantity) lines."""
    return sum(apply_discount(price, percent) * quantity for price, quantity in lines)
