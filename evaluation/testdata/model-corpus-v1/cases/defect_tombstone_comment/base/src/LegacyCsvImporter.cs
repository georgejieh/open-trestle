using System.Collections.Generic;
using System.Globalization;

namespace Inventory;

internal static class LegacyCsvImporter
{
    public static IEnumerable<Item> Read(IEnumerable<string> lines)
    {
        foreach (var line in lines)
        {
            var fields = line.Split(',');
            yield return new Item(fields[0], int.Parse(fields[1], CultureInfo.InvariantCulture));
        }
    }
}
