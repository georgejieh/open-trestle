using System.Collections.Generic;
using System.Text.Json;

namespace Inventory;

internal static class JsonImporter
{
    public static IEnumerable<Item> Read(string json) =>
        JsonSerializer.Deserialize<List<Item>>(json) ?? new List<Item>();
}
