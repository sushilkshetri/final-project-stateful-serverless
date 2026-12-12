package shared

import (
	"cmp"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

// The routes of the HTTP API. Both sides serve exactly these, so the load
// tests send the same requests to either one. They use the "METHOD /path"
// form of Go's http.ServeMux.
const (
	RouteBook       = "POST /events/{id}/book"  // body {"userId": "..."}
	RouteReset      = "POST /events/{id}/reset" // back to a full house, before a test run
	RouteGetEvent   = "GET /events/{id}"
	RouteAdd        = "POST /counters/{id}/add" // adds 1
	RouteGetCounter = "GET /counters/{id}"
	RouteHealth     = "GET /healthz" // the load balancer's health check
)

// MaxBodyBytes limits the size of one request body.
const MaxBodyBytes = 64 << 10

// Serve runs handler as an HTTP server on the port in PORT, or on
// defaultPort if PORT is not set. It only returns if the server fails.
func Serve(handler http.Handler, defaultPort string) {
	srv := &http.Server{
		Addr:              ":" + cmp.Or(os.Getenv("PORT"), defaultPort),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("listening on %s", srv.Addr)
	log.Fatal(srv.ListenAndServe())
}

// WriteJSON sends v as a JSON answer with the given status code.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
