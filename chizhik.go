package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type chizhikState struct {
	Store       ChizhikStore `json:"store"`
	Budget      float64      `json:"budget"`
	PriceSource string       `json:"priceSource"`
	PriceStatus string       `json:"priceStatus,omitempty"`
	Plan        *ChizhikPlan `json:"plan,omitempty"`
}

const oldBundledPriceSource = "https://ration-prices.2-26-53-201.sslip.io/prices.json"
const priceSourceByShop = "https://ration-prices.2-26-53-201.sslip.io/prices/{shopId}.json"

// priceSourceClient has a bounded transport: source URLs are untrusted input
// and must never be allowed to hang the UI or grow without limit.
var priceSourceClient = &http.Client{
	Timeout: 12 * time.Second,
	Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
		MaxIdleConns:        4,
		IdleConnTimeout:     15 * time.Second,
		TLSHandshakeTimeout: 4 * time.Second,
		DisableKeepAlives:   true,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 1 {
			return errors.New("перенаправления источника цен запрещены")
		}
		return nil
	},
}

func validPriceSourceURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Fragment != "" {
		return false
	}
	if strings.EqualFold(u.Scheme, "https") {
		return true
	}
	host := u.Hostname()
	return strings.EqualFold(u.Scheme, "http") && (host == "127.0.0.1" || host == "localhost" || host == "::1")
}

func normalizePriceSource(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !validPriceSourceURL(raw) && !strings.Contains(raw, "{shopId}") {
		return "", invalid("Источник цен должен быть HTTPS-ссылкой, для локальных тестов — http://127.0.0.1")
	}
	if strings.Contains(raw, "{shopId}") && !validPriceSourceURL(strings.ReplaceAll(raw, "{shopId}", "check")) {
		return "", invalid("Некорректный шаблон источника цен")
	}
	return raw, nil
}

func fetchChizhikPrices(ctx context.Context, sourceURL string) (map[string]float64, error) {
	if !validPriceSourceURL(sourceURL) {
		return nil, invalid("Не задан корректный источник цен")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, invalid("Не удалось создать запрос к источнику цен")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := priceSourceClient.Do(req)
	if err != nil {
		return nil, failure{502, "Источник цен недоступен"}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, failure{502, fmt.Sprintf("Источник цен вернул HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		return nil, failure{502, "Не удалось прочитать ответ источника цен"}
	}
	trimmed := bytes.TrimSpace(body)
	if trimmed[0] != '{' {
		return nil, invalid("Источник цен должен возвращать JSON-объект")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return nil, invalid("Источник цен должен возвращать JSON с ценами товаров")
	}
	if object == nil {
		return nil, invalid("Источник цен должен возвращать JSON-объект")
	}
	valid := make(map[string]bool, len(defaultChizhikItems))
	for _, it := range defaultChizhikItems {
		valid[it.ID] = true
	}
	prices := make(map[string]float64, len(object))
	for id, rawPrice := range object {
		if !valid[id] {
			continue
		}
		var price float64
		if err := json.Unmarshal(rawPrice, &price); err != nil || math.IsNaN(price) || math.IsInf(price, 0) || price < 1 || price > 20000 {
			continue
		}
		prices[id] = math.Round(price*100) / 100
	}
	if len(prices) == 0 {
		return nil, invalid("В источнике цен нет подходящих товаров")
	}
	return prices, nil
}

func priceSourceURL(sourceURL string, store ChizhikStore) string {
	if !strings.Contains(sourceURL, "{shopId}") {
		return sourceURL
	}
	shopID := chizhikShopID(store)
	if shopID == "" {
		return ""
	}
	return strings.ReplaceAll(sourceURL, "{shopId}", shopID)
}

func chizhikShopID(store ChizhikStore) string {
	if id := extractShopID(store.ShopID); id != "" {
		return id
	}
	return extractShopID(store.ID)
}

func (a *app) refreshChizhikPrices(ctx context.Context, store ChizhikStore, sourceURL string, requireSuccess bool) (int, string, error) {
	sourceURL = priceSourceURL(sourceURL, store)
	if sourceURL == "" {
		return 0, "Для автообновления цен укажите shopId магазина Чижика.", nil
	}
	prices, err := fetchChizhikPrices(ctx, sourceURL)
	if err != nil {
		if requireSuccess {
			return 0, "", err
		}
		return 0, "Не удалось обновить цены автоматически, использованы сохранённые.", nil
	}
	storeID := chizhikPriceStoreID(store)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		if requireSuccess {
			return 0, "", err
		}
		return 0, "Не удалось сохранить автоматические цены, использованы сохранённые.", nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO chizhik_prices(store_id, item_id, price, origin) VALUES(?,?,?,'auto')
		ON CONFLICT(store_id, item_id) DO UPDATE SET price=excluded.price, origin='auto'
		WHERE chizhik_prices.origin='auto'`)
	if err != nil {
		tx.Rollback()
		if requireSuccess {
			return 0, "", err
		}
		return 0, "Не удалось сохранить автоматические цены, использованы сохранённые.", nil
	}
	count := 0
	for id, price := range prices {
		if _, err := stmt.ExecContext(ctx, storeID, id, price); err != nil {
			stmt.Close()
			tx.Rollback()
			if requireSuccess {
				return 0, "", err
			}
			return 0, "Не удалось сохранить автоматические цены, использованы сохранённые.", nil
		}
		count++
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		if requireSuccess {
			return 0, "", err
		}
		return 0, "Не удалось сохранить автоматические цены, использованы сохранённые.", nil
	}
	shopID := chizhikShopID(store)
	if shopID == "" {
		shopID = strings.TrimSpace(store.Address)
	}
	if shopID == "" {
		shopID = "базовые цены"
	}
	return count, fmt.Sprintf("Цены обновлены автоматически: %d товаров для %s.", count, shopID), nil
}

func chizhikPriceStoreID(store ChizhikStore) string {
	if id := chizhikShopID(store); id != "" {
		return "shop:" + id
	}
	if id := strings.TrimSpace(store.ID); id != "" {
		return id
	}
	return defaultStore.ID
}

func (a *app) saveChizhikPriceSource(r *http.Request) (any, error) {
	var req struct {
		SourceURL string `json:"sourceUrl"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	sourceURL, err := normalizePriceSource(req.SourceURL)
	if err != nil {
		return nil, err
	}
	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	st.PriceSource = sourceURL
	st.PriceStatus = ""
	if sourceURL != "" {
		if priceSourceURL(sourceURL, st.Store) == "" {
			return nil, invalid("Для автообновления цен укажите shopId магазина Чижика")
		}

		_, status, err := a.refreshChizhikPrices(r.Context(), st.Store, sourceURL, true)
		if err != nil {
			return nil, err
		}

		st.PriceStatus = status
	}
	if err := a.saveChizhikState(st); err != nil {
		return nil, err
	}
	return a.getChizhik()
}

type ChizhikStore struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Address  string  `json:"address"`
	City     string  `json:"city,omitempty"`
	ShopID   string  `json:"shopId,omitempty"`
	Lat      float64 `json:"lat,omitempty"`
	Lon      float64 `json:"lon,omitempty"`
	Distance float64 `json:"distanceKm,omitempty"`
}

type ChizhikItem struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Category     string    `json:"category"`
	PackGrams    float64   `json:"packGrams"`
	Weighted     bool      `json:"weighted,omitempty"`
	DefaultPrice float64   `json:"defaultPrice"`
	Price        float64   `json:"price"`
	Custom       bool      `json:"custom,omitempty"`
	Per100       Nutrition `json:"per100"`
}

type PlanEntry struct {
	ItemID string    `json:"itemId"`
	Name   string    `json:"name"`
	Meal   string    `json:"meal"`
	Grams  float64   `json:"grams"`
	Per100 Nutrition `json:"per100"`
	Total  Nutrition `json:"total"`
}

type PlanDay struct {
	Day   int         `json:"day"`
	Total Nutrition   `json:"total"`
	Items []PlanEntry `json:"items"`
}

type ShoppingItem struct {
	ItemID    string  `json:"itemId"`
	Name      string  `json:"name"`
	Weighted  bool    `json:"weighted,omitempty"`
	NeedGrams float64 `json:"needGrams"`
	PackGrams float64 `json:"packGrams"`
	Packs     int     `json:"packs,omitempty"`
	BuyGrams  float64 `json:"buyGrams"`
	UnitPrice float64 `json:"unitPrice"`
	TotalCost float64 `json:"totalCost"`
}

type ChizhikPlan struct {
	StoreID      string         `json:"storeId"`
	StoreName    string         `json:"storeName"`
	Budget       float64        `json:"budget"`
	TotalCost    float64        `json:"totalCost"`
	WithinBudget bool           `json:"withinBudget"`
	Tier         string         `json:"tier"`
	Seed         int            `json:"seed"`
	Note         string         `json:"note,omitempty"`
	Goal         Nutrition      `json:"goal"`
	DailyAvg     Nutrition      `json:"dailyAvg"`
	Days         []PlanDay      `json:"days"`
	Shopping     []ShoppingItem `json:"shopping"`
}

var defaultStore = ChizhikStore{
	ID:      "default",
	Name:    "Чижик (базовые цены)",
	Address: "Выберите ближайший магазин",
}

// Stores verified by users that may not yet be mapped in OpenStreetMap.
var knownChizhikStores = []ChizhikStore{
	{
		ID:      "chizhik:42982",
		Name:    "Чижик",
		Address: "Добровольческая улица, 6",
		City:    "Новосибирск",
		ShopID:  "42982",
		Lat:     54.8500721,
		Lon:     83.0449126,
	},
}

func extractShopID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if u, err := url.Parse(s); err == nil && u.RawQuery != "" {
		if id := strings.TrimSpace(u.Query().Get("shopId")); id != "" {
			s = id
		}
	}
	digits := true
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			digits = false
			break
		}
	}
	if digits && len(s) >= 3 && len(s) <= 8 {
		return s
	}
	return ""
}

// Typical discounter assortment (Светаево, Вернер, Щедрый год, Гранд Меню, Дикое море, produce).
var defaultChizhikItems = []ChizhikItem{
	// Крупы, гарниры, хлеб
	{ID: "oats", Name: "Овсяные хлопья (Щедрый год)", Category: "Крупы и хлеб", PackGrams: 400, DefaultPrice: 39, Per100: Nutrition{352, 12.3, 6.2, 61.8}},
	{ID: "buckwheat", Name: "Гречка ядрица (Щедрый год)", Category: "Крупы и хлеб", PackGrams: 800, DefaultPrice: 69, Per100: Nutrition{330, 12.6, 3.3, 62.1}},
	{ID: "rice", Name: "Рис круглозёрный (Щедрый год)", Category: "Крупы и хлеб", PackGrams: 800, DefaultPrice: 89, Per100: Nutrition{344, 6.7, 0.7, 78.9}},
	{ID: "pasta", Name: "Макароны твёрдых сортов (Щедрый год)", Category: "Крупы и хлеб", PackGrams: 450, DefaultPrice: 49, Per100: Nutrition{344, 11.0, 1.3, 71.5}},
	{ID: "potato", Name: "Картофель весовой", Category: "Крупы и хлеб", PackGrams: 1000, Weighted: true, DefaultPrice: 49, Per100: Nutrition{77, 2.0, 0.4, 16.3}},
	{ID: "bread", Name: "Хлеб дарницкий нарезной", Category: "Крупы и хлеб", PackGrams: 500, DefaultPrice: 39, Per100: Nutrition{206, 6.6, 1.1, 41.0}},

	// Мясо, птица, рыба, яйца
	{ID: "chicken_breast", Name: "Филе грудки цыплёнка (Вернер)", Category: "Мясо, рыба и яйца", PackGrams: 800, DefaultPrice: 289, Per100: Nutrition{113, 23.6, 1.9, 0.4}},
	{ID: "chicken_drum", Name: "Голень цыплёнка (Вернер)", Category: "Мясо, рыба и яйца", PackGrams: 900, DefaultPrice: 219, Per100: Nutrition{161, 19.3, 9.2, 0}},
	{ID: "turkey_mince", Name: "Фарш из мяса птицы (Вернер)", Category: "Мясо, рыба и яйца", PackGrams: 500, DefaultPrice: 189, Per100: Nutrition{143, 19.5, 7.2, 0}},
	{ID: "pollock", Name: "Филе минтая зам. (Дикое море)", Category: "Мясо, рыба и яйца", PackGrams: 600, DefaultPrice: 249, Per100: Nutrition{72, 15.9, 0.9, 0}},
	{ID: "eggs", Name: "Яйцо куриное С1, 10 шт", Category: "Мясо, рыба и яйца", PackGrams: 600, DefaultPrice: 99, Per100: Nutrition{157, 12.7, 11.5, 0.7}},
	{ID: "tuna", Name: "Тунец натуральный консерв.", Category: "Мясо, рыба и яйца", PackGrams: 185, DefaultPrice: 139, Per100: Nutrition{96, 21.0, 1.0, 0}},

	// Молочные продукты

	{ID: "milk", Name: "Молоко 2,5% (Светаево)", Category: "Молочка", PackGrams: 930, DefaultPrice: 69, Per100: Nutrition{52, 2.8, 2.5, 4.7}},
	{ID: "kefir", Name: "Кефир 2,5% (Светаево)", Category: "Молочка", PackGrams: 930, DefaultPrice: 69, Per100: Nutrition{50, 3.0, 2.5, 4.0}},
	{ID: "yogurt", Name: "Йогурт натуральный (Светаево)", Category: "Молочка", PackGrams: 250, DefaultPrice: 64, Per100: Nutrition{66, 6.0, 2.0, 6.0}},
	{ID: "sourcream", Name: "Сметана 15% (Светаево)", Category: "Молочка", PackGrams: 300, DefaultPrice: 74, Per100: Nutrition{158, 2.6, 15.0, 3.6}},
	{ID: "cheese", Name: "Сыр Российский (Светаево)", Category: "Молочка", PackGrams: 200, DefaultPrice: 149, Per100: Nutrition{363, 23.0, 29.5, 0}},

	// Овощи и фрукты
	{ID: "cabbage", Name: "Капуста белокочанная", Category: "Овощи и фрукты", PackGrams: 1000, Weighted: true, DefaultPrice: 39, Per100: Nutrition{28, 1.8, 0.1, 4.7}},
	{ID: "carrot", Name: "Морковь свежая", Category: "Овощи и фрукты", PackGrams: 1000, Weighted: true, DefaultPrice: 49, Per100: Nutrition{35, 1.3, 0.1, 6.9}},
	{ID: "cucumber", Name: "Огурцы свежие", Category: "Овощи и фрукты", PackGrams: 1000, Weighted: true, DefaultPrice: 139, Per100: Nutrition{15, 0.8, 0.1, 2.8}},
	{ID: "tomato", Name: "Томаты свежие", Category: "Овощи и фрукты", PackGrams: 1000, Weighted: true, DefaultPrice: 169, Per100: Nutrition{20, 1.1, 0.2, 3.8}},
	{ID: "frozen_veg", Name: "Овощная смесь зам. (Гранд Меню)", Category: "Овощи и фрукты", PackGrams: 400, DefaultPrice: 89, Per100: Nutrition{42, 2.2, 0.3, 7.5}},
	{ID: "apple", Name: "Яблоки свежие", Category: "Овощи и фрукты", PackGrams: 1000, Weighted: true, DefaultPrice: 119, Per100: Nutrition{47, 0.4, 0.4, 9.8}},
	{ID: "banana", Name: "Бананы свежие", Category: "Овощи и фрукты", PackGrams: 1000, Weighted: true, DefaultPrice: 139, Per100: Nutrition{89, 1.1, 0.3, 22.8}},

	// Масла, орехи, бобовые
	{ID: "oil", Name: "Масло подсолнечное рафин.", Category: "Жиры и перекусы", PackGrams: 900, DefaultPrice: 109, Per100: Nutrition{899, 0, 99.9, 0}},
	{ID: "peanuts", Name: "Арахис жареный", Category: "Жиры и перекусы", PackGrams: 200, DefaultPrice: 99, Per100: Nutrition{585, 26.0, 49.0, 10.0}},
	{ID: "beans", Name: "Фасоль консервированная", Category: "Жиры и перекусы", PackGrams: 400, DefaultPrice: 69, Per100: Nutrition{99, 6.7, 0.3, 17.4}},
}

type storeCache struct {
	mu      sync.Mutex
	entries map[string][]ChizhikStore
	expires time.Time
}

var nominatimCache storeCache

type nominatimPlace struct {
	PlaceID     int64  `json:"place_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Category    string `json:"category"`
	Type        string `json:"type"`
	Lat         string `json:"lat"`
	Lon         string `json:"lon"`
	Address     struct {
		Road        string `json:"road"`
		HouseNumber string `json:"house_number"`
		City        string `json:"city"`
		Town        string `json:"town"`
		Village     string `json:"village"`
		Suburb      string `json:"suburb"`
	} `json:"address"`
}

func fetchNominatim(r *http.Request, endpoint string) ([]nominatimPlace, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Ration/"+currentVersion+" (personal food diary)")
	req.Header.Set("Accept-Language", "ru")
	client := http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, failure{502, "Не удалось связаться с картой OpenStreetMap. Проверьте интернет."}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, failure{502, "Поиск магазинов временно недоступен. Попробуйте позже."}
	}
	var places []nominatimPlace
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&places); err != nil {
		return nil, failure{502, "Не удалось прочитать ответ карты."}
	}
	return places, nil
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return r * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

func toChizhikStores(places []nominatimPlace, refLat, refLon float64, hasRef bool) []ChizhikStore {
	seen := make(map[string]bool)
	out := make([]ChizhikStore, 0, len(places))
	for _, p := range places {
		lower := strings.ToLower(p.Name + " " + p.DisplayName)
		if !strings.Contains(lower, "чижик") {
			continue
		}
		if p.Category != "" && p.Category != "shop" && p.Category != "amenity" && p.Category != "building" {
			continue
		}
		lat, _ := strconv.ParseFloat(p.Lat, 64)
		lon, _ := strconv.ParseFloat(p.Lon, 64)
		city := p.Address.City
		if city == "" {
			city = p.Address.Town
		}
		if city == "" {
			city = p.Address.Village
		}
		city = strings.TrimPrefix(city, "городской округ ")
		addr := strings.TrimSpace(strings.TrimSpace(p.Address.Road + " " + p.Address.HouseNumber))
		if addr == "" {
			parts := strings.Split(p.DisplayName, ",")
			if len(parts) > 1 {
				addr = strings.TrimSpace(strings.Join(parts[1:min(3, len(parts))], ", "))
			} else {
				addr = p.DisplayName
			}
		}
		id := fmt.Sprintf("osm:%d", p.PlaceID)
		if seen[id] {
			continue
		}
		seen[id] = true
		st := ChizhikStore{
			ID:      id,
			Name:    "Чижик",
			Address: addr,
			City:    city,
			Lat:     lat,
			Lon:     lon,
		}
		if hasRef && lat != 0 && lon != 0 {
			st.Distance = math.Round(haversineKm(refLat, refLon, lat, lon)*10) / 10
		}
		out = append(out, st)
	}
	if hasRef {
		sort.Slice(out, func(i, j int) bool { return out[i].Distance < out[j].Distance })
	}
	return out
}

func searchChizhikStores(r *http.Request) (any, error) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := utf8.RuneCountInString(query); n < 2 || n > 180 {
		return nil, invalid("Введите город, адрес или ссылку chizhik.club")
	}

	// Direct shopId or chizhik.club/catalog/?shopId=... link.
	if shopID := extractShopID(query); shopID != "" {
		for _, k := range knownChizhikStores {
			if k.ShopID == shopID {
				return []ChizhikStore{k}, nil
			}
		}
		return []ChizhikStore{{
			ID:      "chizhik:" + shopID,
			Name:    "Чижик #" + shopID,
			Address: "Каталог chizhik.club (shopId " + shopID + ")",
			ShopID:  shopID,
		}}, nil
	}

	key := strings.ToLower(query)
	nominatimCache.mu.Lock()
	if time.Now().After(nominatimCache.expires) {
		nominatimCache.entries = make(map[string][]ChizhikStore)
		nominatimCache.expires = time.Now().Add(time.Hour)
	}
	if cached, ok := nominatimCache.entries[key]; ok {
		nominatimCache.mu.Unlock()
		return cached, nil
	}
	nominatimCache.mu.Unlock()

	// 1. Geocode the user's location so we can sort by distance and search nearby.
	var refLat, refLon float64
	var hasRef bool
	geoURL := "https://nominatim.openstreetmap.org/search?format=jsonv2&addressdetails=1&limit=1&countrycodes=ru&q=" + url.QueryEscape(query)
	if geo, err := fetchNominatim(r, geoURL); err == nil && len(geo) > 0 {
		refLat, _ = strconv.ParseFloat(geo[0].Lat, 64)
		refLon, _ = strconv.ParseFloat(geo[0].Lon, 64)
		hasRef = refLat != 0 && refLon != 0
	}

	// 2. Collect matching verified stores (text match or within 25 km of geocoded point).
	var stores []ChizhikStore
	seenAddr := make(map[string]bool)
	for _, k := range knownChizhikStores {
		hay := strings.ToLower(k.Name + " " + k.Address + " " + k.City + " " + k.ShopID)
		matched := strings.Contains(hay, key)
		if !matched {
			words := strings.Fields(strings.NewReplacer(",", " ", ".", " ").Replace(key))
			if len(words) > 0 {
				all := true
				for _, w := range words {
					if utf8.RuneCountInString(w) < 2 {
						continue
					}
					if !strings.Contains(hay, w) {
						all = false
						break
					}
				}
				matched = all
			}
		}
		dist := 0.0
		if hasRef && k.Lat != 0 && k.Lon != 0 {
			dist = math.Round(haversineKm(refLat, refLon, k.Lat, k.Lon)*10) / 10
			if dist <= 25 {
				matched = true
			}
		}
		if matched {
			st := k
			if hasRef {
				st.Distance = dist
			}
			stores = append(stores, st)
			seenAddr[strings.ToLower(st.Address)] = true
		}
	}

	// 3. Search OpenStreetMap Nominatim for "Чижик <query>".
	directURL := "https://nominatim.openstreetmap.org/search?format=jsonv2&addressdetails=1&limit=15&countrycodes=ru&q=" + url.QueryEscape("Чижик "+query)
	places, err := fetchNominatim(r, directURL)
	if err != nil && len(stores) == 0 {
		return nil, err
	}
	osmStores := toChizhikStores(places, refLat, refLon, hasRef)

	// 4. If user typed a street/district and direct search found few stores, search bounded around ref point.
	if len(osmStores) < 3 && hasRef {
		dLat := 0.16
		dLon := 0.25
		viewbox := fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", refLon-dLon, refLat+dLat, refLon+dLon, refLat-dLat)
		boxURL := "https://nominatim.openstreetmap.org/search?format=jsonv2&addressdetails=1&limit=15&countrycodes=ru&bounded=1&viewbox=" + viewbox + "&q=" + url.QueryEscape("Чижик")
		if more, err := fetchNominatim(r, boxURL); err == nil {
			combined := append(places, more...)
			osmStores = toChizhikStores(combined, refLat, refLon, hasRef)
		}
	}

	for _, s := range osmStores {
		if !seenAddr[strings.ToLower(s.Address)] {
			stores = append(stores, s)
			seenAddr[strings.ToLower(s.Address)] = true
		}
	}
	if hasRef {
		sort.SliceStable(stores, func(i, j int) bool { return stores[i].Distance < stores[j].Distance })
	}

	if len(stores) > 15 {
		stores = stores[:15]
	}
	nominatimCache.mu.Lock()
	nominatimCache.entries[key] = stores
	nominatimCache.mu.Unlock()
	return stores, nil
}

func newChizhikState() chizhikState {
	return chizhikState{
		Store:       defaultStore,
		Budget:      2500,
		PriceSource: priceSourceByShop,
	}
}

func (a *app) loadChizhikState() (chizhikState, error) {
	st := newChizhikState()
	var raw string
	err := a.db.QueryRow("SELECT data FROM chizhik_state WHERE id=1").Scan(&raw)
	if err == sql.ErrNoRows {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	var saved chizhikState
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return st, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return st, nil
	}
	rawSource, hasSource := fields["priceSource"]
	if !hasSource || string(rawSource) == `"`+oldBundledPriceSource+`"` {
		saved.PriceSource = priceSourceByShop
	} else if err := json.Unmarshal(rawSource, &saved.PriceSource); err != nil {
		saved.PriceSource = st.PriceSource
	}
	st = saved
	if st.Store.ID == "" {
		st.Store = defaultStore
	}
	if st.Budget <= 0 {
		st.Budget = 2500
	}
	return st, nil
}

type priceValue struct {
	price  float64
	custom bool
}

func (a *app) saveChizhikState(st chizhikState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = a.db.Exec("INSERT INTO chizhik_state(id,data) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", string(raw))
	return err
}

func (a *app) chizhikCatalog(store ChizhikStore) ([]ChizhikItem, error) {
	priceStoreID := chizhikPriceStoreID(store)
	rows, err := a.db.Query("SELECT item_id, price, origin FROM chizhik_prices WHERE store_id=?", priceStoreID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	manual := make(map[string]float64)
	auto := make(map[string]float64)
	for rows.Next() {
		var id, origin string
		var price float64
		if err := rows.Scan(&id, &price, &origin); err != nil {
			return nil, err
		}
		if origin == "auto" {
			auto[id] = price
		} else {
			manual[id] = price
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	merged := make(map[string]priceValue, len(manual)+len(auto))
	for id, price := range auto {
		if price > 0 {
			merged[id] = priceValue{price: price, custom: false}
		}
	}
	for id, price := range manual {
		if price > 0 {
			merged[id] = priceValue{price: price, custom: true}
		}
	}
	items := make([]ChizhikItem, len(defaultChizhikItems))
	for i, base := range defaultChizhikItems {
		base.Price = base.DefaultPrice
		if value, ok := merged[base.ID]; ok {
			base.Price = value.price
			base.Custom = value.custom
		}
		items[i] = base
	}
	return items, nil
}

func (a *app) chizhikPriceOverview(storeID string) (any, error) {
	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	items, err := a.chizhikCatalog(st.Store)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"sourceUrl": st.PriceSource,
		"status":    st.PriceStatus,
		"items":     items,
	}, nil
}

func (a *app) getChizhik() (any, error) {
	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	items, err := a.chizhikCatalog(st.Store)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"store":       st.Store,
		"budget":      st.Budget,
		"priceSource": st.PriceSource,
		"priceStatus": st.PriceStatus,
		"items":       items,
		"plan":        st.Plan,
	}, nil
}

func (a *app) saveChizhikStore(r *http.Request) (any, error) {
	var store ChizhikStore
	if err := decode(r, &store); err != nil {
		return nil, err
	}
	store.ID = strings.TrimSpace(store.ID)
	store.Name = strings.TrimSpace(store.Name)
	store.Address = strings.TrimSpace(store.Address)
	store.City = strings.TrimSpace(store.City)
	rawShopID := strings.TrimSpace(store.ShopID)
	if rawShopID != "" && extractShopID(rawShopID) == "" {
		return nil, invalid("Укажите корректную ссылку chizhik.club/catalog/ или числовой shopId")
	}
	store.ShopID = extractShopID(rawShopID)
	if store.Name == "" {
		store.Name = "Чижик"
	}
	if store.ID == "" {
		if store.ShopID != "" {
			store.ID = "chizhik:" + store.ShopID
		} else if store.Address != "" {
			store.ID = "custom:" + strings.ToLower(store.Address)
		}
	}
	if store.ID == "" || store.Address == "" || utf8.RuneCountInString(store.Address) > 200 {
		return nil, invalid("Укажите адрес магазина")
	}
	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	if st.Plan != nil && st.Plan.StoreID != chizhikPriceStoreID(store) {
		st.Plan = nil
	}
	st.Store = store
	if err := a.saveChizhikState(st); err != nil {
		return nil, err
	}
	return a.getChizhik()
}

func (a *app) saveChizhikPrices(r *http.Request) (any, error) {
	var req struct {
		Reset  bool               `json:"reset"`
		Prices map[string]float64 `json:"prices"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	if req.Reset {
		if _, err := a.db.Exec("DELETE FROM chizhik_prices WHERE store_id=? AND origin='manual'", chizhikPriceStoreID(st.Store)); err != nil {
			return nil, err
		}
		return a.getChizhik()
	}
	validIDs := make(map[string]float64, len(defaultChizhikItems))
	for _, it := range defaultChizhikItems {
		validIDs[it.ID] = it.DefaultPrice
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for id, price := range req.Prices {
		def, ok := validIDs[id]
		if !ok {
			continue
		}
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 1 || price > 20000 {
			return nil, invalid("Укажите корректную цену в рублях")
		}
		rounded := math.Round(price*100) / 100
		if math.Abs(rounded-def) < 0.01 {
			if _, err := tx.Exec("DELETE FROM chizhik_prices WHERE store_id=? AND item_id=? AND origin='manual'", chizhikPriceStoreID(st.Store), id); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.Exec(`INSERT INTO chizhik_prices(store_id,item_id,price,origin) VALUES(?,?,?,'manual')
				ON CONFLICT(store_id,item_id) DO UPDATE SET price=excluded.price, origin='manual'`, chizhikPriceStoreID(st.Store), id, rounded); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return a.getChizhik()
}

type mealSpec struct {
	meal   string
	itemID string
	grams  float64
	flex   bool // can be scaled to match calorie target
}

type tierSpec struct {
	name string
	days [][]mealSpec
}

// 3 budget tiers, each with 5 varied days (~2000 kcal base before scaling to user's goals).
var chizhikTiers = []tierSpec{
	{
		name: "Сбалансированный",
		days: [][]mealSpec{
			{
				{"breakfast", "oats", 70, true}, {"breakfast", "milk", 200, false}, {"breakfast", "banana", 120, false},
				{"lunch", "chicken_breast", 180, true}, {"lunch", "buckwheat", 80, true}, {"lunch", "cucumber", 120, false}, {"lunch", "oil", 10, false},
				{"dinner", "cottage5", 180, true}, {"dinner", "sourcream", 30, false}, {"dinner", "apple", 150, false},
				{"snack", "eggs", 120, false}, {"snack", "cheese", 35, true}, {"snack", "bread", 50, true},
			},
			{
				{"breakfast", "eggs", 180, true}, {"breakfast", "bread", 60, true}, {"breakfast", "tomato", 120, false}, {"breakfast", "oil", 10, false},
				{"lunch", "turkey_mince", 170, true}, {"lunch", "rice", 80, true}, {"lunch", "frozen_veg", 150, false},
				{"dinner", "pollock", 200, true}, {"dinner", "potato", 250, true}, {"dinner", "cabbage", 150, false}, {"dinner", "oil", 10, false},
				{"snack", "yogurt", 250, false}, {"snack", "peanuts", 30, true},
			},
			{
				{"breakfast", "cottage5", 180, true}, {"breakfast", "yogurt", 100, false}, {"breakfast", "banana", 120, false},
				{"lunch", "chicken_drum", 220, true}, {"lunch", "pasta", 80, true}, {"lunch", "tomato", 130, false},
				{"dinner", "tuna", 185, false}, {"dinner", "buckwheat", 70, true}, {"dinner", "cucumber", 130, false}, {"dinner", "oil", 10, false},
				{"snack", "kefir", 300, false}, {"snack", "apple", 150, false}, {"snack", "peanuts", 30, true},
			},
			{
				{"breakfast", "oats", 70, true}, {"breakfast", "milk", 200, false}, {"breakfast", "peanuts", 25, true},
				{"lunch", "chicken_breast", 180, true}, {"lunch", "rice", 80, true}, {"lunch", "frozen_veg", 150, false}, {"lunch", "oil", 10, false},
				{"dinner", "turkey_mince", 160, true}, {"dinner", "potato", 250, true}, {"dinner", "cabbage", 150, false},
				{"snack", "cheese", 40, true}, {"snack", "bread", 50, true}, {"snack", "apple", 150, false},
			},
			{
				{"breakfast", "eggs", 180, true}, {"breakfast", "cheese", 35, true}, {"breakfast", "bread", 60, true}, {"breakfast", "cucumber", 100, false},
				{"lunch", "pollock", 200, true}, {"lunch", "buckwheat", 80, true}, {"lunch", "carrot", 100, false}, {"lunch", "oil", 10, false},
				{"dinner", "chicken_drum", 220, true}, {"dinner", "pasta", 75, true}, {"dinner", "frozen_veg", 100, false},
				{"snack", "kefir", 300, false}, {"snack", "banana", 120, false},
			},
		},
	},
	{
		name: "Оптимальный",
		days: [][]mealSpec{
			{
				{"breakfast", "oats", 75, true}, {"breakfast", "milk", 200, false}, {"breakfast", "banana", 120, false},
				{"lunch", "chicken_drum", 220, true}, {"lunch", "buckwheat", 85, true}, {"lunch", "cabbage", 150, false}, {"lunch", "oil", 10, false},
				{"dinner", "cottage5", 180, true}, {"dinner", "sourcream", 30, false}, {"dinner", "apple", 150, false},
				{"snack", "eggs", 120, false}, {"snack", "bread", 60, true}, {"snack", "peanuts", 25, true},
			},
			{
				{"breakfast", "eggs", 180, true}, {"breakfast", "bread", 70, true}, {"breakfast", "carrot", 100, false}, {"breakfast", "oil", 10, false},
				{"lunch", "chicken_breast", 180, true}, {"lunch", "rice", 85, true}, {"lunch", "frozen_veg", 150, false},
				{"dinner", "chicken_drum", 200, true}, {"dinner", "potato", 280, true}, {"dinner", "cabbage", 150, false},
				{"snack", "kefir", 300, false}, {"snack", "apple", 150, false},
			},
			{
				{"breakfast", "cottage5", 180, true}, {"breakfast", "sourcream", 40, false}, {"breakfast", "banana", 120, false},
				{"lunch", "chicken_breast", 180, true}, {"lunch", "pasta", 85, true}, {"lunch", "cabbage", 150, false}, {"lunch", "oil", 10, false},
				{"dinner", "eggs", 180, true}, {"dinner", "buckwheat", 75, true}, {"dinner", "carrot", 100, false},
				{"snack", "kefir", 300, false}, {"snack", "peanuts", 30, true},
			},
			{
				{"breakfast", "oats", 75, true}, {"breakfast", "milk", 200, false}, {"breakfast", "peanuts", 30, true},
				{"lunch", "chicken_drum", 220, true}, {"lunch", "rice", 85, true}, {"lunch", "frozen_veg", 150, false}, {"lunch", "oil", 10, false},
				{"dinner", "cottage5", 180, true}, {"dinner", "bread", 60, true}, {"dinner", "apple", 150, false},
				{"snack", "kefir", 300, false}, {"snack", "banana", 120, false},
			},
			{
				{"breakfast", "eggs", 180, true}, {"breakfast", "bread", 70, true}, {"breakfast", "cabbage", 120, false}, {"breakfast", "oil", 10, false},
				{"lunch", "chicken_breast", 180, true}, {"lunch", "buckwheat", 85, true}, {"lunch", "carrot", 120, false},
				{"dinner", "chicken_drum", 220, true}, {"dinner", "potato", 280, true}, {"dinner", "frozen_veg", 100, false},
				{"snack", "milk", 250, false}, {"snack", "peanuts", 30, true},
			},
		},
	},
	{
		name: "Экономный",
		days: [][]mealSpec{
			{
				{"breakfast", "oats", 80, true}, {"breakfast", "milk", 200, false}, {"breakfast", "peanuts", 25, true},
				{"lunch", "chicken_drum", 200, true}, {"lunch", "buckwheat", 90, true}, {"lunch", "cabbage", 160, false}, {"lunch", "oil", 10, false},
				{"dinner", "cottage5", 180, true}, {"dinner", "bread", 60, true},
				{"snack", "eggs", 120, false}, {"snack", "apple", 150, false},
			},
			{
				{"breakfast", "eggs", 180, true}, {"breakfast", "bread", 80, true}, {"breakfast", "carrot", 100, false}, {"breakfast", "oil", 10, false},
				{"lunch", "chicken_drum", 200, true}, {"lunch", "pasta", 90, true}, {"lunch", "cabbage", 160, false},
				{"dinner", "beans", 200, true}, {"dinner", "potato", 280, true}, {"dinner", "oil", 10, false},
				{"snack", "milk", 250, false}, {"snack", "peanuts", 30, true},
			},
			{
				{"breakfast", "oats", 80, true}, {"breakfast", "milk", 200, false}, {"breakfast", "apple", 150, false},
				{"lunch", "chicken_drum", 200, true}, {"lunch", "rice", 90, true}, {"lunch", "carrot", 120, false}, {"lunch", "oil", 10, false},
				{"dinner", "cottage5", 180, true}, {"dinner", "bread", 60, true},
				{"snack", "eggs", 120, false}, {"snack", "peanuts", 30, true},
			},
			{
				{"breakfast", "eggs", 180, true}, {"breakfast", "oats", 60, true}, {"breakfast", "milk", 150, false},
				{"lunch", "chicken_drum", 200, true}, {"lunch", "buckwheat", 90, true}, {"lunch", "cabbage", 160, false}, {"lunch", "oil", 10, false},
				{"dinner", "beans", 200, true}, {"dinner", "pasta", 80, true},
				{"snack", "apple", 150, false}, {"snack", "peanuts", 30, true},
			},
			{
				{"breakfast", "oats", 80, true}, {"breakfast", "milk", 200, false}, {"breakfast", "peanuts", 25, true},
				{"lunch", "chicken_drum", 200, true}, {"lunch", "potato", 300, true}, {"lunch", "cabbage", 160, false}, {"lunch", "oil", 10, false},
				{"dinner", "eggs", 180, true}, {"dinner", "rice", 80, true}, {"dinner", "carrot", 100, false},
				{"snack", "bread", 70, true}, {"snack", "apple", 150, false},
			},
		},
	},
}

func buildTierPlan(tier tierSpec, catalog map[string]ChizhikItem, goal Nutrition, seed int, calScale float64) ([]PlanDay, []ShoppingItem, float64, Nutrition) {
	days := make([]PlanDay, 5)
	need := make(map[string]float64)
	var sum Nutrition
	targetCal := goal.Calories * calScale

	for d := 0; d < 5; d++ {
		tmpl := tier.days[(d+seed)%len(tier.days)]
		var baseFixed, baseFlex float64
		for _, spec := range tmpl {
			it := catalog[spec.itemID]
			cal := it.Per100.Portion(spec.grams).Calories
			if spec.flex {
				baseFlex += cal
			} else {
				baseFixed += cal
			}
		}
		factor := 1.0
		if baseFlex > 0 {
			factor = (targetCal - baseFixed) / baseFlex
			if factor < 0.55 {
				factor = 0.55
			}
			if factor > 1.85 {
				factor = 1.85
			}
		}
		var dayTotal Nutrition
		entries := make([]PlanEntry, 0, len(tmpl))
		for _, spec := range tmpl {
			it := catalog[spec.itemID]
			grams := spec.grams
			if spec.flex {
				grams = math.Round(grams*factor/5) * 5
				if grams < 20 {
					grams = 20
				}
			}
			total := it.Per100.Portion(grams)
			dayTotal.Add(total)
			need[spec.itemID] += grams
			entries = append(entries, PlanEntry{
				ItemID: it.ID,
				Name:   it.Name,
				Meal:   spec.meal,
				Grams:  grams,
				Per100: it.Per100,
				Total:  total,
			})
		}
		sum.Add(dayTotal)
		days[d] = PlanDay{Day: d + 1, Total: dayTotal, Items: entries}
	}

	shopping := make([]ShoppingItem, 0, len(need))
	var totalCost float64
	for id, grams := range need {
		it := catalog[id]
		var s ShoppingItem
		s.ItemID = id
		s.Name = it.Name
		s.Weighted = it.Weighted
		s.NeedGrams = math.Round(grams)
		s.PackGrams = it.PackGrams
		s.UnitPrice = it.Price
		if it.Weighted {
			buyGrams := math.Ceil(grams/100) * 100
			if buyGrams < 200 {
				buyGrams = 200
			}
			s.BuyGrams = buyGrams
			s.TotalCost = math.Round((buyGrams/it.PackGrams)*it.Price*100) / 100
		} else {
			packs := int(math.Ceil(grams / it.PackGrams))
			if packs < 1 {
				packs = 1
			}
			s.Packs = packs
			s.BuyGrams = float64(packs) * it.PackGrams
			s.TotalCost = math.Round(float64(packs)*it.Price*100) / 100
		}
		totalCost += s.TotalCost
		shopping = append(shopping, s)
	}
	sort.Slice(shopping, func(i, j int) bool {
		if shopping[i].TotalCost == shopping[j].TotalCost {
			return shopping[i].Name < shopping[j].Name
		}
		return shopping[i].TotalCost > shopping[j].TotalCost
	})

	avg := Nutrition{
		Calories: math.Round(sum.Calories / 5),
		Protein:  math.Round(sum.Protein/5*10) / 10,
		Fat:      math.Round(sum.Fat/5*10) / 10,
		Carbs:    math.Round(sum.Carbs/5*10) / 10,
	}
	return days, shopping, math.Round(totalCost*100) / 100, avg
}

func (a *app) generateChizhikPlan(r *http.Request) (any, error) {
	var req struct {
		Budget float64 `json:"budget"`
		Seed   int     `json:"seed"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if math.IsNaN(req.Budget) || math.IsInf(req.Budget, 0) || req.Budget < 500 || req.Budget > 50000 {
		return nil, invalid("Укажите бюджет на 5 дней от 500 до 50 000 ₽")
	}
	if req.Seed < 0 {
		req.Seed = 0
	}

	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	priceNote := ""
	if st.PriceSource != "" {
		_, status, err := a.refreshChizhikPrices(r.Context(), st.Store, st.PriceSource, false)
		if err != nil {
			return nil, err
		}
		if status != "" {
			st.PriceStatus = status
			priceNote = status
		}
	}
	items, err := a.chizhikCatalog(st.Store)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]ChizhikItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	goalSettings, err := a.goals()
	if err != nil {
		return nil, err
	}
	goal := Nutrition{2000, 125, 67, 225}
	if s, ok := goalSettings.(Settings); ok && s.Goals.Calories > 0 {
		goal = s.Goals
	}

	var chosenDays []PlanDay
	var chosenShopping []ShoppingItem
	var chosenCost float64
	var chosenAvg Nutrition
	var chosenTier string
	withinBudget := false
	note := priceNote

	// Try tiers from balanced to economy at full calorie target.
	for _, tier := range chizhikTiers {
		days, shop, cost, avg := buildTierPlan(tier, byID, goal, req.Seed, 1.0)
		chosenDays, chosenShopping, chosenCost, chosenAvg, chosenTier = days, shop, cost, avg, tier.name
		if cost <= req.Budget {
			withinBudget = true
			break
		}
	}

	// If even the economy tier exceeds budget, try slightly leaner portions (down to 80% kcal) to fit.
	if !withinBudget {
		econ := chizhikTiers[len(chizhikTiers)-1]
		for _, scale := range []float64{0.92, 0.85, 0.78} {
			days, shop, cost, avg := buildTierPlan(econ, byID, goal, req.Seed, scale)
			if cost <= req.Budget {
				chosenDays, chosenShopping, chosenCost, chosenAvg, chosenTier = days, shop, cost, avg, econ.name
				withinBudget = true
				note = priceNote + " Порции немного уменьшены, чтобы уложиться в заданный бюджет."
				break
			}
			if cost < chosenCost {
				chosenDays, chosenShopping, chosenCost, chosenAvg, chosenTier = days, shop, cost, avg, econ.name
			}
		}
	}

	if !withinBudget {
		if priceNote != "" && note != priceNote {
			note = priceNote + " " + fmt.Sprintf("Минимальная корзина под вашу норму КБЖУ стоит около %.0f ₽. Показан самый экономный вариант — можно увеличить бюджет или скорректировать цены магазина.", chosenCost)
		} else {
			note = fmt.Sprintf("Минимальная корзина под вашу норму КБЖУ стоит около %.0f ₽. Показан самый экономный вариант — можно увеличить бюджет или скорректировать цены магазина.", chosenCost)
		}
	}

	plan := &ChizhikPlan{
		StoreID:      chizhikPriceStoreID(st.Store),
		StoreName:    st.Store.Name,
		Budget:       math.Round(req.Budget),
		TotalCost:    chosenCost,
		WithinBudget: withinBudget,
		Tier:         chosenTier,
		Seed:         req.Seed,
		Note:         note,
		Goal:         goal,
		DailyAvg:     chosenAvg,
		Days:         chosenDays,
		Shopping:     chosenShopping,
	}
	st.Budget = math.Round(req.Budget)
	st.PriceStatus = note
	st.Plan = plan
	if err := a.saveChizhikState(st); err != nil {
		return nil, err
	}
	return plan, nil
}

func (a *app) applyChizhikDay(r *http.Request) (any, error) {
	var req struct {
		Date string `json:"date"`
		Day  int    `json:"day"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if _, err := time.Parse(time.DateOnly, req.Date); err != nil {
		return nil, invalid("Проверьте дату")
	}
	st, err := a.loadChizhikState()
	if err != nil {
		return nil, err
	}
	if st.Plan == nil || req.Day < 1 || req.Day > len(st.Plan.Days) {
		return nil, invalid("Сначала составьте план питания")
	}
	dayPlan := st.Plan.Days[req.Day-1]
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, it := range dayPlan.Items {
		n := it.Per100
		if _, err := tx.Exec(`INSERT INTO entries(date,meal,name,grams,calories,protein,fat,carbs)
			VALUES(?,?,?,?,?,?,?,?)`, req.Date, it.Meal, it.Name, it.Grams, n.Calories, n.Protein, n.Fat, n.Carbs); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return len(dayPlan.Items), nil
}
