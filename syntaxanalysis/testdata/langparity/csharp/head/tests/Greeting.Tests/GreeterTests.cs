using Xunit;

namespace Greeting.Tests;

public class GreeterTests
{
    [Fact]
    public void GreetsByName()
    {
        Assert.Equal("Hello, Ada", new Greeter().Greet("Ada", false));
    }
}
