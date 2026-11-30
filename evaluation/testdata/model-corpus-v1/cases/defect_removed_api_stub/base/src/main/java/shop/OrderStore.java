package shop;

import java.util.ArrayList;
import java.util.List;

/** Reads orders from an in-memory list. */
public final class OrderStore {
    private final List<Order> orders;

    public OrderStore(List<Order> orders) {
        this.orders = new ArrayList<>(orders);
    }

    /**
     * Returns every order.
     *
     * @deprecated Loads everything at once; use {@link #fetchPage(int, int)}.
     */
    @Deprecated
    public List<Order> fetchAll() {
        return new ArrayList<>(orders);
    }

    /** Returns up to size orders starting at offset. */
    public List<Order> fetchPage(int offset, int size) {
        if (offset < 0 || size < 0) {
            throw new IllegalArgumentException("offset and size must not be negative");
        }
        int end = (int) Math.min(orders.size(), (long) offset + size);
        if (offset >= end) {
            return List.of();
        }
        return new ArrayList<>(orders.subList(offset, end));
    }
}
