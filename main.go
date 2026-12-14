package main

import (
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"log"
	"net/http"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

//go:embed web
var files embed.FS

type app struct {
	db      *sql.DB
	catalog catalog
}

func openStore(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", path+"?_foreign_keys=on&_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
    CREATE TABLE IF NOT EXISTS users (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        login TEXT UNIQUE,
        password BLOB,
        settings TEXT
    );
    CREATE TABLE IF NOT EXISTS sessions (
        hash BLOB PRIMARY KEY,
        user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        expires INTEGER NOT NULL
    );
    CREATE INDEX IF NOT EXISTS session_expiry ON sessions(expires);
    CREATE INDEX IF NOT EXISTS session_owner ON sessions(user_id);
    CREATE TABLE IF NOT EXISTS entries (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        date TEXT NOT NULL, meal TEXT NOT NULL,
        name TEXT NOT NULL, grams REAL NOT NULL,
        calories REAL NOT NULL, protein REAL NOT NULL, fat REAL NOT NULL, carbs REAL NOT NULL
    );
    CREATE INDEX IF NOT EXISTS diary ON entries(user_id,date);
    `)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

type failure struct {
	status  int
	message string
}

func (e failure) Error() string    { return e.message }
func invalid(message string) error { return failure{400, message} }

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return invalid("Проверьте введённые данные")
	}
	return nil
}

type endpoint func(http.ResponseWriter, *http.Request, int64) (any, error)

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	api := func(pattern string, handle endpoint) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, 16384)
			uid, err := a.currentUser(r)
			var result any
			if err == nil && uid == 0 && pattern != "POST /api/session" {
				err = failure{401, "Сессия истекла. Обновите страницу для входа."}
			}
			if err == nil {
				result, err = handle(w, r, uid)
			}
			if err != nil {
				var f failure
				if !errors.As(err, &f) {
					log.Printf("%s: %v", pattern, err)
					f = failure{500, "Ошибка сервера. Попробуйте ещё раз."}
				}
				w.WriteHeader(f.status)
				result = map[string]string{"error": f.message}
			}
			json.NewEncoder(w).Encode(result)
		})
	}
	api("POST /api/session", a.session)
	api("POST /api/register", a.register)
	api("POST /api/login", a.login)
	api("POST /api/logout", a.logout)
	api("POST /api/calculate", calculate)
	api("PUT /api/goals", a.saveGoals)
	api("GET /api/diary", a.diary)
	api("GET /api/history", a.history)
	api("POST /api/entries", a.saveEntry)
	api("PUT /api/entries/{id}", a.saveEntry)
	api("DELETE /api/entries/{id}", a.deleteEntry)
	api("GET /api/search", a.catalog.search)
	api("GET /api/product/{code}", lookupProduct)
	web, _ := fs.Sub(files, "web")
	mux.Handle("GET /", http.FileServerFS(web))
	return http.NewCrossOriginProtection().Handler(mux)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP address")
	path := flag.String("db", "diary.db", "SQLite path")
	flag.Parse()
	db, err := openStore(*path)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	a := app{db: db}
	server := http.Server{
		Addr: *addr, Handler: a.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Рацион — http://%s", *addr)
	log.Fatal(server.ListenAndServe())
}
