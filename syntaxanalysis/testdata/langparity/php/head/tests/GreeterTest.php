<?php

namespace Greet\Tests;

use Greet\Greeter;
use PHPUnit\Framework\TestCase;

final class GreeterTest extends TestCase
{
    public function testGreet(): void
    {
        $this->assertSame('Hello, Ada', (new Greeter())->greet('Ada', false));
    }
}
