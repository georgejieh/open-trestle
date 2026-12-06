package routes

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func Routes(cache *Cache) http.Handler {
	r := chi.NewRouter()
	r.Get("/users/{id}", getUser)
	r.Post("/users", createUser)
	r.Handle("/metrics", metrics)
	r.Get(usersPath, getUser)
	cache.Get(r, "users")
	return r
}
