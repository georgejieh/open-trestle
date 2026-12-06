var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();

app.MapGet("/", () => "Hello");
app.MapPost("/todos", (Todo todo) => Results.Created($"/todos/{todo.Id}", todo));
app.MapDelete($"/todos/{prefix}", (int id) => Results.NoContent());
app.Map("/health", () => "ok");
app.Run();
