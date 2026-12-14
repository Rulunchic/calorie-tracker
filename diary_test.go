package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalDiary(t *testing.T) {
	path := t.TempDir() + "/test.db"
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	a := app{db: db}
	defer func() { a.db.Close() }()
	request := func(method, path, body string, want int) []byte {
		t.Helper()
		status, data := a.response(httptest.NewRequest(method, "/api/"+path, strings.NewReader(body)))
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, data)
		}
		return data
	}
	const day = "diary?date=2026-03-01"
	check := func(want Nutrition) {
		t.Helper()
		var got struct{ Total Nutrition }
		if err := json.Unmarshal(request("GET", day, "", 200), &got); err != nil {
			t.Fatal(err)
		}
		if got.Total != want {
			t.Errorf("got %+v, want %+v", got.Total, want)
		}
	}
	check(Nutrition{})
	const portion = `{"date":"2026-03-01","meal":"lunch","name":"Каша","grams":152.5,
        "per100":{"calories":120,"protein":5,"fat":4,"carbs":16}}`
	request("POST", "entries", portion, 200)
	request("POST", "entries", portion, 200)
	const goals = `{"goals":{"calories":2200,"protein":130,"fat":60,"carbs":260}}`
	request("PUT", "goals", goals, 200)
	db.Close()
	a.db, err = openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	check(Nutrition{366, 15.25, 12.2, 48.8})
	if !strings.Contains(string(request("GET", "goals", "", 200)), "2200") {
		t.Fatal("missing goals")
	}
	request("PUT", "entries/1", strings.Replace(portion, "152.5", "200", 1), 200)
	request("DELETE", "entries/2", "", 200)
	check(Nutrition{240, 10, 8, 32})
	if !strings.Contains(string(request("GET", "history?month=2026-03", "", 200)), "2026-03-01") {
		t.Fatal("missing history")
	}
	request("POST", "session", "", 404)
}

func TestRelease(t *testing.T) {
	var rel release
	err := json.Unmarshal([]byte(`{"tag_name":"v1.10.0","assets":[{"name":"ration.apk","state":"uploaded"}]}`), &rel)
	if err != nil {
		t.Fatal(err)
	}
	if got := rel.available().Download; got != "https://github.com/"+repository+"/releases/download/v1.10.0/ration.apk" {
		t.Fatal(got)
	}
	for _, tag := range []string{"v0.9.9", "v1.0.0", "v1.0.1-alpha", "nightly"} {
		rel.Tag = tag
		if rel.available().Download != "" {
			t.Fatal(tag)
		}
	}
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
