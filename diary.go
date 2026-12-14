package main

import (
	"database/sql"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type Food struct {
	Name   string    `json:"name"`
	Per100 Nutrition `json:"per100"`
}

func (f Food) valid() bool {
	n := f.Per100
	return f.Name != "" && utf8.RuneCountInString(f.Name) <= 140 && n.Calories >= 0 && n.Calories <= 1000 &&
		n.Protein >= 0 && n.Fat >= 0 && n.Carbs >= 0 && n.Protein+n.Fat+n.Carbs <= 101
}

type Entry struct {
	Food
	ID    int64     `json:"id"`
	Date  string    `json:"date"`
	Meal  string    `json:"meal"`
	Grams float64   `json:"grams"`
	Total Nutrition `json:"total"`
}

func (a *app) diary(_ http.ResponseWriter, r *http.Request, id int64) (any, error) {
	date := r.URL.Query().Get("date")
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return nil, invalid("Проверьте дату")
	}
	rows, err := a.db.Query(`SELECT id,meal,name,grams,calories,protein,fat,carbs FROM entries
        WHERE user_id=? AND date=? ORDER BY id`, id, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Entry{}
	var total Nutrition
	for rows.Next() {
		e := Entry{Date: date}
		n := &e.Per100
		if err := rows.Scan(&e.ID, &e.Meal, &e.Name, &e.Grams, &n.Calories, &n.Protein, &n.Fat, &n.Carbs); err != nil {
			return nil, err
		}
		e.Total = n.Portion(e.Grams)
		total.Add(e.Total)
		items = append(items, e)
	}
	return map[string]any{"items": items, "total": total}, rows.Err()
}

func (a *app) history(_ http.ResponseWriter, r *http.Request, id int64) (any, error) {
	month := r.URL.Query().Get("month")
	_, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, invalid("Проверьте месяц")
	}
	rows, err := a.db.Query(`SELECT date,SUM(calories*grams/100),SUM(protein*grams/100),
        SUM(fat*grams/100),SUM(carbs*grams/100) FROM entries
        WHERE user_id=? AND date BETWEEN ? AND ? GROUP BY date ORDER BY date DESC`,
		id, month+"-01", month+"-31")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type day struct {
		Date string `json:"date"`
		Nutrition
	}
	days := []day{}
	for rows.Next() {
		var d day
		if err := rows.Scan(&d.Date, &d.Calories, &d.Protein, &d.Fat, &d.Carbs); err != nil {
			return nil, err
		}
		days = append(days, d)
	}
	return days, rows.Err()
}

func checkChange(row sql.Result, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	n, err := row.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, failure{404, "Запись не найдена. Обновите дневник."}
	}
	return true, nil
}

func (a *app) saveEntry(_ http.ResponseWriter, r *http.Request, id int64) (any, error) {
	var e Entry
	if err := decode(r, &e); err != nil {
		return nil, err
	}
	e.Name = strings.TrimSpace(e.Name)
	if _, err := time.Parse(time.DateOnly, e.Date); err != nil {
		return nil, invalid("Проверьте дату")
	}
	switch e.Meal {
	case "breakfast", "lunch", "dinner", "snack":
	default:
		return nil, invalid("Выберите приём пищи")
	}
	if !e.Food.valid() || e.Grams <= 0 || e.Grams > 10000 {
		return nil, invalid("Проверьте вес и КБЖУ на 100 г. Сумма БЖУ не должна превышать 100 г с учётом округления.")
	}
	n := e.Per100
	if r.Method == http.MethodPost {
		return checkChange(a.db.Exec(`INSERT INTO entries(user_id,date,meal,name,grams,calories,protein,fat,carbs)
          VALUES(?,?,?,?,?,?,?,?,?)`, id, e.Date, e.Meal, e.Name, e.Grams, n.Calories, n.Protein, n.Fat, n.Carbs))
	}
	return checkChange(a.db.Exec(`UPDATE entries SET date=?,meal=?,name=?,grams=?,calories=?,protein=?,fat=?,carbs=?
        WHERE user_id=? AND id=?`, e.Date, e.Meal, e.Name, e.Grams, n.Calories, n.Protein, n.Fat, n.Carbs, id, r.PathValue("id")))
}

func (a *app) deleteEntry(_ http.ResponseWriter, r *http.Request, id int64) (any, error) {
	return checkChange(a.db.Exec("DELETE FROM entries WHERE user_id=? AND id=?", id, r.PathValue("id")))
}
