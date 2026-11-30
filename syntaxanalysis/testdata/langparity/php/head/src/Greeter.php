<?php

namespace Greet;

use Greet\Text\Cleaner;

class Greeter
{
    private const PREFIX = 'Hello, ';

    public function greet(string $name, bool $excited): string
    {
        return self::PREFIX . Cleaner::clean($name) . ($excited ? '!' : '');
    }

    public function shout(string $name): string
    {
        return strtoupper(Cleaner::clean($name));
    }
}
