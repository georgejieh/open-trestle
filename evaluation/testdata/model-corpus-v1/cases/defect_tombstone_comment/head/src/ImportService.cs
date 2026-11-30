using System.Collections.Generic;
using System.IO;

namespace Inventory;

public sealed class ImportService
{
    private readonly List<Item> _items = new();

    public IReadOnlyList<Item> Items => _items;

    public void ImportJson(string path)
    {
        _items.AddRange(JsonImporter.Read(File.ReadAllText(path)));
    }

    // ImportCsv was removed in 3.1 together with LegacyCsvImporter.
    // It read "sku,count" lines from a file; use ImportJson instead.
}
