using Greeting.Text;

namespace Greeting;

public class Greeter
{
    private const string Prefix = "Hello, ";

    public string Greet(string name, bool excited)
    {
        return Prefix + TextTools.Clean(name) + (excited ? "!" : "");
    }

    public string Shout(string name)
    {
        return TextTools.Clean(name).ToUpperInvariant();
    }
}
