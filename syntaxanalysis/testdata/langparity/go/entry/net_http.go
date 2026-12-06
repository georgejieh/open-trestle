package main

import (
	"flag"
	"net/http"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", item)
	mux.Handle("/static/", http.FileServer(http.Dir(".")))
	http.HandleFunc(prefix+"/health", health)
	_ = http.ListenAndServe(*addr, mux)
}

var prefix = "/v1"

func item(w http.ResponseWriter, r *http.Request) {}

func health(w http.ResponseWriter, r *http.Request) {}
