use actix_web::{get, post, web, App, HttpServer, Responder};

#[get("/hello/{name}")]
async fn greet(name: web::Path<String>) -> impl Responder {
    format!("Hello {name}!")
}

#[post("/echo")]
async fn echo(body: String) -> impl Responder {
    body
}

#[actix_web::main]
async fn main() -> std::io::Result<()> {
    HttpServer::new(|| App::new().service(greet).service(echo))
        .bind(("127.0.0.1", 8080))?
        .run()
        .await
}
