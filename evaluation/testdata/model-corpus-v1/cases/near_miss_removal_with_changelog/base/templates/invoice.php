<?php use function App\Money\format_money; ?>
<p>Total: <?= htmlspecialchars(format_money($totalCents, $currency)) ?></p>
