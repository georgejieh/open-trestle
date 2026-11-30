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

    public void ImportCsv(string path)
    {
        _items.AddRange(LegacyCsvImporter.Read(File.ReadAllLines(path)));
    }
}
