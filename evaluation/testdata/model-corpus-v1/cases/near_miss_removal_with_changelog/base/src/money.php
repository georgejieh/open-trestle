<?php

declare(strict_types=1);

namespace App\Money;

/**
 * @deprecated since 2.4.0; use format_money().
 */
function format_cents(int $cents): string
{
    return '$' . number_format($cents / 100, 2);
}

function format_money(int $cents, string $currency): string
{
    return $currency . ' ' . number_format($cents / 100, 2);
}
