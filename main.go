package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

type app struct {
	db      *sql.DB
	catalog catalog
}

func openStore(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
    CREATE TABLE IF NOT EXISTS settings (
        id INTEGER PRIMARY KEY CHECK(id=1),
        data TEXT NOT NULL
    );
    CREATE TABLE IF NOT EXISTS entries (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        date TEXT NOT NULL, meal TEXT NOT NULL,
        name TEXT NOT NULL, grams REAL NOT NULL,
        calories REAL NOT NULL, protein REAL NOT NULL, fat REAL NOT NULL, carbs REAL NOT NULL
    );
    CREATE INDEX IF NOT EXISTS diary ON entries(date);
    CREATE TABLE IF NOT EXISTS chizhik_state (
        id INTEGER PRIMARY KEY CHECK(id=1),
        data TEXT NOT NULL
    );
    CREATE TABLE IF NOT EXISTS chizhik_prices (
        store_id TEXT NOT NULL,
        item_id TEXT NOT NULL,
        price REAL NOT NULL,
        origin TEXT NOT NULL DEFAULT 'manual',
        PRIMARY KEY(store_id, item_id)
    );
    `)
	if err != nil {
		db.Close()
		return nil, err
	}
	var hasOrigin int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('chizhik_prices') WHERE name='origin'`).Scan(&hasOrigin); err != nil {
		db.Close()
		return nil, err
	}
	if hasOrigin == 0 {
		_, err = db.Exec(`ALTER TABLE chizhik_prices ADD COLUMN origin TEXT NOT NULL DEFAULT 'manual'`)
		if err != nil {
			db.Close()
			return nil, err
		}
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

// Tauri calls this dispatcher in-process. The local browser build uses the same operations.
func (a *app) dispatch(r *http.Request) (any, error) {
	path := strings.TrimPrefix(r.URL.Path, "/api/")
	resource, id, _ := strings.Cut(path, "/")
	if id != "" {
		r.SetPathValue("id", id)
		resource += "/{id}"
	}
	switch r.Method + " " + resource {
	case "GET goals":
		return a.goals()
	case "POST calculate":
		return calculate(r)
	case "PUT goals":
		return a.saveGoals(r)
	case "GET diary":
		return a.diary(r)
	case "GET history":
		return a.history(r)
	case "POST entries", "PUT entries/{id}":
		return a.saveEntry(r)
	case "DELETE entries/{id}":
		return a.deleteEntry(r)
	case "GET search":
		return a.catalog.search(r)
	case "GET product/{id}":
		return lookupProduct(r)
	case "GET version":
		return currentVersion, nil
	case "GET updates":
		return checkRelease(r.Context())
	case "GET chizhik":
		return a.getChizhik()
	case "GET chizhik/{id}":
		if r.PathValue("id") == "stores" {
			return searchChizhikStores(r)
		}
		return nil, failure{404, "Неизвестная операция"}
	case "PUT chizhik/{id}":
		switch r.PathValue("id") {
		case "store":
			return a.saveChizhikStore(r)
		case "prices":
			return a.saveChizhikPrices(r)
		case "source":
			return a.saveChizhikPriceSource(r)
		}
		return nil, failure{404, "Неизвестная операция"}
	case "POST chizhik/{id}":
		switch r.PathValue("id") {
		case "plan":
			return a.generateChizhikPlan(r)
		case "apply":
			return a.applyChizhikDay(r)
		}
		return nil, failure{404, "Неизвестная операция"}
	default:
		return nil, failure{404, "Неизвестная операция"}
	}
}

func (a *app) response(r *http.Request) (int, []byte) {
	result, err := a.dispatch(r)
	if err == nil {
		var data []byte
		data, err = json.Marshal(result)
		if err == nil {
			return http.StatusOK, data
		}
	}
	var f failure
	if !errors.As(err, &f) {
		log.Printf("%s: %v", r.URL.Path, err)
		f = failure{500, "Ошибка приложения. Попробуйте ещё раз."}
	}
	data, _ := json.Marshal(map[string]string{"error": f.message})
	return f.status, data
}
