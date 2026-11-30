using Greeting.Text;

namespace Greeting;

public class Greeter
{
    private const string Prefix = "Hello, ";

    public string Greet(string name)
    {
        return Prefix + TextTools.Clean(name);
    }

    public string Farewell(string name)
    {
        return "Goodbye, " + TextTools.Clean(name);
    }
}
