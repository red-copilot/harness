// Command mcl-app is the deliberately vulnerable service used by the minimal
// closed-loop fixture. It has exactly one weakness on purpose: /login accepts
// every request, so "five rapid POSTs all returned 200" is a real, checkable
// finding instead of a simulation.
//
// It is NOT a target for anything except this fixture. Do not expose it.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		// No rate limit, no lockout, no delay: this is the bug.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, "login accepted for %q\n", r.FormValue("user"))
	})
	addr := os.Getenv("MCL_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18080"
	}
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("mcl fixture listening on http://%s", addr)
	log.Fatal(server.ListenAndServe())
}
