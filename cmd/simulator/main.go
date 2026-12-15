package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"pltr/internal/adapters/fakeerp"
	"pltr/internal/domain"
	"time"
)

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		http.Error(w, err.Error(), 400)
		return false
	}
	return true
}
func main() {
	clock := domain.Baseline()
	due := clock.Now().Add(40 * time.Minute)
	e := fakeerp.New()
	m := http.NewServeMux()
	m.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"now": clock.Now(), "deadline": domain.Deadline(clock, due), "erp": e.Snapshot()})
	})
	m.HandleFunc("POST /advance", func(w http.ResponseWriter, r *http.Request) {
		var a struct{ Minutes int }
		if !read(w, r, &a) {
			return
		}
		if a.Minutes < 1 || a.Minutes > 1440 {
			http.Error(w, "invalid minutes", 400)
			return
		}
		clock.Advance(time.Duration(a.Minutes) * time.Minute)
	})
	m.HandleFunc("PUT /faults", func(w http.ResponseWriter, r *http.Request) {
		var f fakeerp.Faults
		if !read(w, r, &f) {
			return
		}
		if f.DelayMS < 0 || f.DelayMS > 60000 {
			http.Error(w, "invalid delay", 400)
			return
		}
		e.Configure(f)
	})
	m.HandleFunc("GET /receipts/{key}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := e.Lookup(r.PathValue("key"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(v)
	})
	m.HandleFunc("POST /complete", func(w http.ResponseWriter, r *http.Request) {
		var c fakeerp.Command
		if !read(w, r, &c) {
			return
		}
		v, err := e.Complete(r.Context(), c)
		if errors.Is(err, fakeerp.ErrLost) {
			panic(http.ErrAbortHandler)
		}
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		json.NewEncoder(w).Encode(v)
	})
	log.Fatal(http.ListenAndServe(":8090", m))
}
