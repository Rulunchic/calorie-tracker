package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiaryOwnershipAndPortions(t *testing.T) {
	db, err := openStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	routes := (&app{db: db}).routes()
	request := func(cookie *http.Cookie, method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		routes.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, res.Code, res.Body)
		}
		return res
	}
	one := request(nil, "POST", "session", "", 200).Result().Cookies()[0]
	other := request(nil, "POST", "session", "", 200).Result().Cookies()[0]
	portion := `{"date":"2026-03-01","meal":"lunch","name":"Каша","grams":152.5,
        "per100":{"calories":120,"protein":5,"fat":4,"carbs":16}}`
	request(one, "POST", "entries", portion, 200)
	request(one, "POST", "entries", portion, 200)
	account := `{"login":"проверка","password":"testing-password"}`
	request(one, "POST", "register", account, 200)
	request(other, "DELETE", "entries/1", "", 404)
	request(other, "PUT", "entries/1", portion, 404)
	const path = "diary?date=2026-03-01"
	request(one, "GET", path, "", 401)
	check := func(cookie *http.Cookie, path string, want Nutrition) {
		t.Helper()
		var day struct{ Total Nutrition }
		res := request(cookie, "GET", path, "", 200)
		if err := json.Unmarshal(res.Body.Bytes(), &day); err != nil {
			t.Fatal(err)
		}
		if day.Total != want {
			t.Errorf("got %+v, want %+v", day.Total, want)
		}
	}
	check(other, path, Nutrition{})
	active := request(other, "POST", "login", account, 200).Result().Cookies()[0]
	check(active, path, Nutrition{366, 15.25, 12.2, 48.8})
	check(active, "diary?date=2026-03-02", Nutrition{})
}

func TestCatalogMissingValues(t *testing.T) {
	data := `{"hits":[
       {"product_name":"Неполные данные","nutriments":{"energy-kcal_100g":57}},
       {"product_name":"Яблоко","nutriments":{"energy-kcal_100g":52,"proteins_100g":0.299999997,"fat_100g":0,"carbohydrates_100g":12}}
    ]}`
	var result struct{ Hits []catalogProduct }
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		t.Fatal(err)
	}
	foods := searchResults(result.Hits)
	if len(foods) != 1 || foods[0].Per100 != (Nutrition{52, 0.3, 0, 12}) {
		t.Fatalf("foods=%v", foods)
	}
}

func TestRussianLabels(t *testing.T) {
	if name := russianName("Kartoschka", "Тістечка бісквіт картошка", "Сырок Fresh", "Пирожное «Картошка»"); name != "Пирожное «Картошка»" {
		t.Fatal(name)
	}
	if name := russianName("Творог 5%", "Творог"); name != "Творог 5%" {
		t.Fatal(name)
	}
}

func TestPackageWeight(t *testing.T) {
	for _, test := range []struct {
		product catalogProduct
		want    float64
	}{
		{catalogProduct{Quantity: "0,25 кг"}, 250},
		{catalogProduct{Quantity: "125g"}, 125},
		{catalogProduct{Amount: "350", Unit: "g"}, 350},
		{catalogProduct{Amount: "330", Unit: "ml", Quantity: "330 мл"}, 0},
		{catalogProduct{Quantity: "2 x 50 g"}, 0},
	} {
		if got := test.product.grams(); got != test.want {
			t.Errorf("%+v: got %g, want %g", test.product, got, test.want)
		}
	}
}
