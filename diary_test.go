package main

import (
	"encoding/json"
	"net/http"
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

func TestChizhikPlanAndPrices(t *testing.T) {
	path := t.TempDir() + "/diary.db"
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db}

	call := func(method, target, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/"+target, strings.NewReader(body))
		code, data := a.response(req)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, target, code, data)
		}
		return data
	}
	priceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"oats":48,"chicken_drum":199}`))
	}))
	defer priceServer.Close()
	sourceRaw := call("PUT", "chizhik/source", `{"sourceUrl":"`+priceServer.URL+`"}`, 200)
	if !strings.Contains(string(sourceRaw), `"updated":2`) {
		t.Fatalf("unexpected source response: %s", sourceRaw)
	}
	stateRaw := call("GET", "chizhik", "", 200)
	if !strings.Contains(string(stateRaw), `"priceSource":"`+priceServer.URL+`"`) {
		t.Fatalf("source not saved: %s", stateRaw)
	}

	// Select a nearby store and customize a price for it.
	call("PUT", "chizhik/store", `{"id":"osm:123","name":"Чижик","address":"ул. Шевченко 34/1","city":"Новосибирск"}`, 200)
	call("PUT", "chizhik/prices", `{"prices":{"oats":55,"chicken_drum":249}}`, 200)

	raw := call("POST", "chizhik/plan", `{"budget":3000,"seed":0}`, 200)
	var plan ChizhikPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Days) != 5 || len(plan.Shopping) == 0 {
		t.Fatalf("unexpected plan: days=%d shop=%d", len(plan.Days), len(plan.Shopping))
	}
	if !plan.WithinBudget || plan.TotalCost > 3000 {
		t.Fatalf("expected within budget 3000, got cost=%v within=%v", plan.TotalCost, plan.WithinBudget)
	}
	if plan.StoreID != "osm:123" {
		t.Fatalf("storeId=%s", plan.StoreID)
	}

	// The source re-applies its prices before each plan; the manual save above
	// remains a fallback only while the source is disabled.
	foundOats := false
	for _, s := range plan.Shopping {
		if s.ItemID == "oats" {
			foundOats = true
			if s.UnitPrice != 48 {
				t.Fatalf("expected auto oats price 48, got %v", s.UnitPrice)
			}
		}
	}
	if !foundOats {
		t.Fatal("expected oats in shopping list")
	}
	if !strings.Contains(plan.Note, "Цены обновлены автоматически") {
		t.Fatalf("missing auto-price note: %s", plan.Note)
	}

	// Apply Day 1 to diary and verify entries were inserted.
	call("POST", "chizhik/apply", `{"date":"2026-12-15","day":1}`, 200)
	var diaryResp struct {
		Items []Entry   `json:"items"`
		Total Nutrition `json:"total"`
	}
	if err := json.Unmarshal(call("GET", "diary?date=2026-12-15", "", 200), &diaryResp); err != nil {
		t.Fatal(err)
	}
	if len(diaryResp.Items) != len(plan.Days[0].Items) || diaryResp.Total.Calories < 1200 {
		t.Fatalf("unexpected diary after apply: items=%d kcal=%v", len(diaryResp.Items), diaryResp.Total.Calories)
	}

	// Verify shopId extraction and direct lookup by URL.
	if got := extractShopID("https://chizhik.club/catalog/?shopId=42982"); got != "42982" {
		t.Fatalf("extractShopID=%q", got)
	}
	storeRaw := call("GET", "chizhik/stores?q=https%3A%2F%2Fchizhik.club%2Fcatalog%2F%3FshopId%3D42982", "", 200)
	if !strings.Contains(string(storeRaw), "Добровольческая") || !strings.Contains(string(storeRaw), "42982") {
		t.Fatalf("expected Dobrovolcheskaya store for shopId 42982, got %s", storeRaw)
	}
}
