<?php

namespace Greet;

use Greet\Text\Cleaner;

class Greeter
{
    private const PREFIX = 'Hello, ';

    public function greet(string $name): string
    {
        return self::PREFIX . Cleaner::clean($name);
    }

    public function farewell(string $name): string
    {
        return 'Goodbye, ' . Cleaner::clean($name);
    }
}
