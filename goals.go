package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
)

type Profile struct {
	Sex      string  `json:"sex"`
	Age      int     `json:"age"`
	Height   float64 `json:"height"`
	Weight   float64 `json:"weight"`
	Activity string  `json:"activity"`
	Aim      string  `json:"aim"`
}
type Settings struct {
	Goals   Nutrition `json:"goals"`
	Profile *Profile  `json:"profile"`
}

func (p Profile) targets() (Nutrition, error) {
	activity := map[string]float64{"minimal": 1.2, "light": 1.375, "moderate": 1.55, "high": 1.725, "intense": 1.9}[p.Activity]
	aim := map[string]float64{"lose": 0.9, "maintain": 1, "gain": 1.1}[p.Aim]
	correction, ok := map[string]float64{"male": 5, "female": -161}[p.Sex]
	if !ok || activity == 0 || aim == 0 || p.Age < 18 || p.Age > 100 || p.Height < 100 || p.Height > 250 || p.Weight < 30 || p.Weight > 350 {
		return Nutrition{}, invalid("Проверьте параметры. Расчёт доступен с 18 лет.")
	}
	basal := 10*p.Weight + 6.25*p.Height - 5*float64(p.Age) + correction
	kcal := math.Round(basal * activity * aim)
	return Nutrition{kcal, math.Round(kcal * 0.25 / 4), math.Round(kcal * 0.30 / 9), math.Round(kcal * 0.45 / 4)}, nil
}

func calculate(r *http.Request) (any, error) {
	var p Profile
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	return p.targets()
}

func (a *app) saveGoals(r *http.Request) (any, error) {
	var settings Settings
	if err := decode(r, &settings); err != nil {
		return nil, err
	}
	g := settings.Goals
	if g.Calories < 1 || g.Calories > 15000 || g.Protein <= 0 || g.Fat <= 0 || g.Carbs <= 0 || g.Protein > 2000 || g.Fat > 2000 || g.Carbs > 2000 {
		return nil, invalid("Проверьте значения дневных целей")
	}
	if settings.Profile != nil {
		if _, err := settings.Profile.targets(); err != nil {
			return nil, err
		}
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	_, err = a.db.Exec("INSERT INTO settings (id,data) VALUES (1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", string(data))
	return settings, err
}

func (a *app) goals() (any, error) {
	var data string
	err := a.db.QueryRow("SELECT data FROM settings WHERE id=1").Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}
