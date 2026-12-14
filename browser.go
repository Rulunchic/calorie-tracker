//go:build !android

package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"time"
)

//go:embed web
var files embed.FS

func main() {
	db, err := openStore("ration.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	a := app{db: db}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		status, data := a.response(r)
		w.WriteHeader(status)
		w.Write(data)
	})
	web, _ := fs.Sub(files, "web")
	mux.Handle("GET /", http.FileServerFS(web))
	server := http.Server{
		Addr: "127.0.0.1:8080", Handler: http.NewCrossOriginProtection().Handler(mux),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second,
	}
	log.Printf("Рацион — http://%s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
