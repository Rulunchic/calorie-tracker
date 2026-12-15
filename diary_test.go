package main

import (
	"context"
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
		t.Fatalf("download=%q", got)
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
		switch r.URL.Path {
		case "/prices/42982.json":
			_, _ = w.Write([]byte(`{"oats":48,"chicken_drum":199}`))
		case "/prices/12345.json":
			_, _ = w.Write([]byte(`{"oats":77}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer priceServer.Close()
	sourceURL := priceServer.URL + "/prices/{shopId}.json"
	call("PUT", "chizhik/store", `{"id":"chizhik:42982","shopId":"https://chizhik.club/catalog/?shopId=42982","name":"Чижик","address":"Добровольческая улица, 6","city":"Новосибирск"}`, 200)
	sourceRaw := call("PUT", "chizhik/source", `{"sourceUrl":"`+sourceURL+`"}`, 200)
	if !strings.Contains(string(sourceRaw), `"priceStatus":"Цены обновлены автоматически: 2 товаров для 42982."`) {
		t.Fatalf("unexpected source response: %s", sourceRaw)
	}
	var sourceState struct {
		PriceSource string `json:"priceSource"`
	}
	if err := json.Unmarshal(sourceRaw, &sourceState); err != nil {
		t.Fatal(err)
	}
	if sourceState.PriceSource != sourceURL {
		t.Fatalf("source not saved: %s", sourceRaw)
	}
	stateRaw := call("GET", "chizhik", "", 200)
	if !strings.Contains(string(stateRaw), `"priceSource":"`+sourceURL+`"`) {
		t.Fatalf("source not saved: %s", stateRaw)
	}
	// Select another shop and ensure its own prices are fetched and stored separately.
	call("PUT", "chizhik/store", `{"id":"chizhik:12345","shopId":"https://chizhik.club/catalog/?shopId=12345","name":"Чижик","address":"ул. Ленина, 1","city":"Новосибирск"}`, 200)
	call("GET", "chizhik", "", 200)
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
	if plan.StoreID != "shop:12345" {
		t.Fatalf("storeId=%s", plan.StoreID)
	}
	foundOats := false
	for _, s := range plan.Shopping {
		if s.ItemID == "oats" {
			foundOats = true
			if s.UnitPrice != 77 {
				t.Fatalf("expected shop-specific auto oats price 77, got %v", s.UnitPrice)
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

func TestPriceSourceDefaultAndMigration(t *testing.T) {
	db, err := openStore(t.TempDir() + "/source.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db}
	st, err := a.loadChizhikState()
	if err != nil {
		t.Fatal(err)
	}
	if st.PriceSource != priceSourceByShop {
		t.Fatalf("default source=%q, want %q", st.PriceSource, priceSourceByShop)
	}

	_, err = a.db.Exec(`INSERT INTO chizhik_state(id,data) VALUES(1,?)`, `{"store":{"id":"default","address":"x"},"budget":2500,"priceSource":"https://ration-prices.2-26-53-201.sslip.io/prices.json"}`)
	if err != nil {
		t.Fatal(err)
	}
	st, err = a.loadChizhikState()
	if err != nil {
		t.Fatal(err)
	}
	if st.PriceSource != priceSourceByShop {
		t.Fatalf("migrated source=%q, want %q", st.PriceSource, priceSourceByShop)
	}

	_, err = a.db.Exec(`UPDATE chizhik_state SET data=? WHERE id=1`, `{"store":{"id":"default","address":"x"},"budget":2500,"priceSource":""}`)
	if err != nil {
		t.Fatal(err)
	}
	st, err = a.loadChizhikState()
	if err != nil {
		t.Fatal(err)
	}
	if st.PriceSource != "" {
		t.Fatalf("explicitly disabled source=%q, want empty", st.PriceSource)
	}
}

func TestPriceSourceFallbackAndValidation(t *testing.T) {
	if got := priceSourceURL("https://example.test/prices/{shopId}.json", ChizhikStore{}); got != "" {
		t.Fatalf("shop-less source URL=%q, want empty", got)
	}
	if got := priceSourceURL("https://example.test/prices/{shopId}.json", ChizhikStore{ShopID: "12345"}); got != "https://example.test/prices/12345.json" {
		t.Fatalf("template source URL=%q", got)
	}
	if got := priceSourceURL(priceSourceByShop, ChizhikStore{ShopID: "https://chizhik.club/catalog/?shopId=42982"}); got != "https://ration-prices.2-26-53-201.sslip.io/prices/42982.json" {
		t.Fatalf("shop source URL=%q", got)
	}
	if got := priceSourceURL(priceSourceByShop, ChizhikStore{ID: "osm:1"}); got != "" {
		t.Fatalf("shop-less source URL=%q, want empty", got)
	}
	if _, err := fetchChizhikPrices(context.Background(), priceSourceByShop); err == nil {
		t.Fatal("expected unresolved template URL to be rejected")
	}

}
func TestChizhikPriceIsolationAndManualFallback(t *testing.T) {
	db, err := openStore(t.TempDir() + "/isolation.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db}
	call := func(method, target, body string, want int) []byte {
		t.Helper()
		code, data := a.response(httptest.NewRequest(method, "/api/"+target, strings.NewReader(body)))
		if code != want {
			t.Fatalf("%s %s: %d %s", method, target, code, data)
		}
		return data
	}
	itemPrice := func(raw []byte, id string) (float64, bool) {
		var st struct {
			Items []struct {
				ID     string  `json:"id"`
				Price  float64 `json:"price"`
				Custom bool    `json:"custom"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		for _, it := range st.Items {
			if it.ID == id {
				return it.Price, it.Custom
			}
		}
		return 0, false
	}

	call("PUT", "chizhik/store", `{"id":"shopA","shopId":"42982","address":"A"}`, 200)
	call("PUT", "chizhik/prices", `{"prices":{"oats":55}}`, 200)
	call("PUT", "chizhik/store", `{"id":"shopB","shopId":"12345","address":"B"}`, 200)
	price, custom := itemPrice(call("GET", "chizhik", "", 200), "oats")
	if price != 39 || custom {
		t.Fatalf("shop B leaked shop A price: price=%v custom=%v", price, custom)
	}

	requested := []string{}
	priceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Path)
		if strings.HasPrefix(r.URL.Path, "/fail/") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"oats":48,"milk":66,"unknown":1,"bad":"free"}`))
	}))
	defer priceServer.Close()
	call("PUT", "chizhik/source", `{"sourceUrl":"`+priceServer.URL+`/prices/{shopId}.json"}`, 200)
	if len(requested) != 1 || requested[0] != "/prices/12345.json" {
		t.Fatalf("unexpected source requests: %v", requested)
	}
	price, custom = itemPrice(call("GET", "chizhik", "", 200), "oats")
	if price != 48 || custom {
		t.Fatalf("auto oats: price=%v custom=%v", price, custom)
	}

	call("PUT", "chizhik/store", `{"id":"shopA","shopId":"42982","address":"A"}`, 200)
	price, custom = itemPrice(call("GET", "chizhik", "", 200), "oats")
	if price != 55 || !custom {
		t.Fatalf("manual fallback lost: price=%v custom=%v", price, custom)
	}

	requested = nil
	call("PUT", "chizhik/source", `{"sourceUrl":"`+priceServer.URL+`/fail/{shopId}.json"}`, 502)
	if len(requested) != 1 || requested[0] != "/fail/42982.json" {
		t.Fatalf("unexpected failed source requests: %v", requested)
	}
	state := call("GET", "chizhik", "", 200)
	price, custom = itemPrice(state, "oats")
	if price != 55 || !custom {
		t.Fatalf("failed save changed prices: price=%v custom=%v", price, custom)
	}
	if !strings.Contains(string(state), `"priceSource":"`+priceServer.URL+`/prices/{shopId}.json"`) {
		t.Fatalf("failed save overwrote source: %s", state)
	}
}

func TestFetchChizhikPricesValidation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good":
			_, _ = w.Write([]byte(`{"oats":12.345,"unknown":7,"bad":"free"}`))
		case "/null":
			_, _ = w.Write([]byte(`null`))
		case "/array":
			_, _ = w.Write([]byte(`[]`))
		case "/empty":
			_, _ = w.Write([]byte(`{"unknown":7}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	prices, err := fetchChizhikPrices(context.Background(), server.URL+"/good")
	if err != nil || prices["oats"] != 12.35 || len(prices) != 1 {
		t.Fatalf("prices=%v err=%v", prices, err)
	}
	for _, path := range []string{"/null", "/array", "/empty", "/fail"} {
		if _, err := fetchChizhikPrices(context.Background(), server.URL+path); err == nil {
			t.Fatalf("expected error for %s", path)
		}
	}
}

func TestSaveChizhikPriceSourceRejectsBadURL(t *testing.T) {
	db, err := openStore(t.TempDir() + "/source-validation.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	body := `{"sourceUrl":"` + server.URL + `/fail/{shopId}.json"}`
	code, data := a.response(httptest.NewRequest("PUT", "/api/chizhik/source", strings.NewReader(body)))
	if code != http.StatusBadRequest {
		t.Fatalf("bad source: %d %s", code, data)
	}
	st, err := a.loadChizhikState()
	if err != nil {
		t.Fatal(err)
	}
	if st.PriceSource != priceSourceByShop {
		t.Fatalf("source=%q, want %q", st.PriceSource, priceSourceByShop)
	}
}
