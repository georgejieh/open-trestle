use axum::{routing::get, Router};

pub fn app() -> Router {
    Router::new()
        .route("/", get(root))
        .route("/users/:id", get(show_user).post(update_user))
        .route(USERS_PATH, any(handler))
}
