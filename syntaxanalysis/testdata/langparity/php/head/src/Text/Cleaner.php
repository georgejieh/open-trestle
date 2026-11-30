<?php

namespace Greet\Text;

class Cleaner
{
    public static function clean(string $value): string
    {
        $trimmed = trim($value);
        return $trimmed;
    }
}
