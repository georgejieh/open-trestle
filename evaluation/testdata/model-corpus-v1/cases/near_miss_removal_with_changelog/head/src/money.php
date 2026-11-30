<?php

declare(strict_types=1);

namespace App\Money;

function format_money(int $cents, string $currency): string
{
    return $currency . ' ' . number_format($cents / 100, 2);
}
