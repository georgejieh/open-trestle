using System.CommandLine;
using System.Threading.Tasks;

class Program
{
    static async Task<int> Main(string[] args)
    {
        var root = new RootCommand("Sample tool");
        var serve = new Command("serve", "Start the server");
        var sync = new Command(syncName);
        root.Add(serve);
        return await root.InvokeAsync(args);
    }
}
