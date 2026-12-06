import Vapor

func routes(_ app: Application) throws {
    app.get("hello") { req in
        "Hello, world!"
    }
    app.post("users", ":id", use: updateUser)
    app.get("files", "\(folder)") { req in
        ""
    }
    app.get(use: index)
    app.delete { req in
        ""
    }
}

func show(_ req: Request) throws -> String {
    try req.parameters.get("id") ?? ""
}
