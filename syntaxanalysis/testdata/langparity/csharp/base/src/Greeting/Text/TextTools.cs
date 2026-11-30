namespace Greeting.Text;

public static class TextTools
{
    public static string Clean(string value)
    {
        var trimmed = value.Trim();
        if (trimmed.Length == 0)
        {
            return "guest";
        }
        return trimmed;
    }
}
