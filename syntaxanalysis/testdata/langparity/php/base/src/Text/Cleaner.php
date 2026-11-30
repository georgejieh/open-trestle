<?php

namespace Greet\Text;

class Cleaner
{
    public static function clean(string $value): string
    {
        $trimmed = trim($value);
        if ($trimmed === '') {
            return 'guest';
        }
        return $trimmed;
    }
}
