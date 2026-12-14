package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type catalog struct {
	mu      sync.Mutex
	recent  []time.Time
	cache   map[string][]Food
	expires time.Time
}

func (c *catalog) search(r *http.Request) (any, error) {
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if n := utf8.RuneCountInString(query); n < 2 || n > 100 {
		return nil, invalid("Введите от 2 до 100 символов")
	}
	c.mu.Lock()
	now := time.Now()
	if now.After(c.expires) {
		c.cache = make(map[string][]Food)
		c.expires = now.Add(time.Hour)
	}
	if foods, ok := c.cache[query]; ok {
		c.mu.Unlock()
		return foods, nil
	}
	for len(c.recent) > 0 && now.Sub(c.recent[0]) >= time.Minute {
		c.recent = c.recent[1:]
	}
	if len(c.recent) >= 10 {
		c.mu.Unlock()
		return nil, failure{429, "Лимит поиска. Повторите через минуту или введите КБЖУ вручную."}
	}
	c.recent = append(c.recent, now)
	c.mu.Unlock()

	endpoint := "https://search.openfoodfacts.org/search?q=" + url.QueryEscape(query) + "&page_size=40&fields=product_name_ru,generic_name_ru,product_name,nutriments"
	var result struct {
		Hits []catalogProduct `json:"hits"`
	}
	if err := readCatalog(r, endpoint, &result); err != nil {
		return nil, err
	}
	foods := searchResults(result.Hits)
	c.mu.Lock()
	c.cache[query] = foods
	c.mu.Unlock()
	return foods, nil
}

func readCatalog(r *http.Request, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Ration/1.0 (personal food diary)")
	client := http.Client{Timeout: 10 * time.Second}
	unavailable := failure{502, "Каталог временно недоступен. Попробуйте ещё раз или введите КБЖУ вручную."}
	resp, err := client.Do(req)
	if err != nil {
		return unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return failure{404, "Продукт не найден. Попробуйте другой код или введите данные вручную."}
	}
	if resp.StatusCode != 200 {
		return unavailable
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(result); err != nil {
		return unavailable
	}
	return nil
}

// The catalog often labels Russian product names as English. Check the actual
// label, preferring the Russian translation over the default one.
var russianLabel = regexp.MustCompile(`^[А-Яа-яЁё0-9 %.,:()«»"'+/–—-]+$`)
var russianLetter = regexp.MustCompile(`[А-Яа-яЁё]`)

func russianName(candidates ...string) string {
	for _, value := range candidates {
		name := strings.Join(strings.Fields(value), " ")
		if utf8.RuneCountInString(name) <= 140 && russianLabel.MatchString(name) && russianLetter.MatchString(name) {
			return name
		}
	}
	return ""
}

type catalogProduct struct {
	Code       string      `json:"code"`
	Name       string      `json:"product_name"`
	Russian    string      `json:"product_name_ru"`
	Generic    string      `json:"generic_name_ru"`
	Categories []string    `json:"categories_tags_ru"`
	Quantity   string      `json:"quantity"`
	Amount     json.Number `json:"product_quantity"`
	Unit       string      `json:"product_quantity_unit"`
	Values     struct {
		Calories *float64 `json:"energy-kcal_100g"`
		Protein  *float64 `json:"proteins_100g"`
		Fat      *float64 `json:"fat_100g"`
		Carbs    *float64 `json:"carbohydrates_100g"`
	} `json:"nutriments"`
}

func (p catalogProduct) nutrition() map[string]float64 {
	values := make(map[string]float64)
	// Keep missing fields blank and retain actual zeros.
	fields := map[string]*float64{
		"calories": p.Values.Calories,
		"protein":  p.Values.Protein,
		"fat":      p.Values.Fat,
		"carbs":    p.Values.Carbs,
	}
	for key, v := range fields {
		if v == nil || *v < 0 || *v > 1000 || (key != "calories" && *v > 100) {
			continue
		}
		values[key] = math.Round(*v*10000) / 10000
	}
	return values
}

func searchResults(hits []catalogProduct) []Food {
	foods := []Food{}
	seen := make(map[string]bool)
	for _, hit := range hits {
		name := russianName(hit.Russian, hit.Name, hit.Generic)
		key := strings.ToLower(name)
		if name == "" || seen[key] {
			continue
		}
		n := hit.nutrition()
		if len(n) != 4 {
			continue
		}
		food := Food{name, Nutrition{n["calories"], n["protein"], n["fat"], n["carbs"]}}
		if food.valid() {
			foods = append(foods, food)
			seen[key] = true
		}
	}
	return foods
}

var weightPattern = regexp.MustCompile(`(?i)^([0-9]+(?:[.,][0-9]+)?)\s*(kg|кг|g|г|гр)\.?(?:\s*℮|\s*e)?$`)

func (p catalogProduct) grams() float64 {
	// Open Food Facts normalizes product_quantity to grams or millilitres.
	// Only use it when the product has a mass unit.
	var grams float64
	switch strings.ToLower(p.Unit) {
	case "g", "г", "kg", "кг":
		grams, _ = p.Amount.Float64()
	}
	if grams == 0 {
		match := weightPattern.FindStringSubmatch(strings.Join(strings.Fields(p.Quantity), " "))
		if match != nil {
			grams, _ = strconv.ParseFloat(strings.ReplaceAll(match[1], ",", "."), 64)
			if strings.EqualFold(match[2], "kg") || strings.EqualFold(match[2], "кг") {
				grams *= 1000
			}
		}
	}
	if grams < 0.01 || grams > 10000 {
		return 0
	}
	return math.Round(grams*1000) / 1000
}

var retailCode = regexp.MustCompile(`^(?:[0-9]{8}|[0-9]{12,14})$`)

func productByCode(r *http.Request, code string) (catalogProduct, error) {
	const fields = "code,product_name_ru,generic_name_ru,product_name,categories_tags_ru,quantity,product_quantity,product_quantity_unit,nutriments"
	var response struct {
		Status  int            `json:"status"`
		Product catalogProduct `json:"product"`
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3500*time.Millisecond)
	defer cancel()
	endpoint := "https://world.openfoodfacts.org/api/v2/product/" + code + ".json?fields=" + fields
	err := readCatalog(r.WithContext(ctx), endpoint, &response)
	if err == nil && response.Status == 1 {
		return response.Product, nil
	}

	// The catalog's separate search index can still resolve a barcode during API outages.
	var result struct {
		Hits []catalogProduct `json:"hits"`
	}
	endpoint = "https://search.openfoodfacts.org/search?q=code%3A" + code + "&page_size=1&fields=" + fields
	if err := readCatalog(r, endpoint, &result); err != nil {
		return catalogProduct{}, err
	}
	if len(result.Hits) == 1 && result.Hits[0].Code == code {
		return result.Hits[0], nil
	}
	return catalogProduct{}, failure{404, "В каталоге нет продукта с таким кодом. Введите данные вручную."}
}

func lookupProduct(r *http.Request) (any, error) {
	code := r.PathValue("id")
	if !retailCode.MatchString(code) {
		return nil, invalid("Проверьте цифры штрихкода")
	}
	if len(code) == 14 && code[0] == '0' {
		code = code[1:]
	}
	p, err := productByCode(r, code)
	if err != nil {
		return nil, err
	}
	name := russianName(p.Russian, p.Name, p.Generic)
	fromCategory := false
	for i := len(p.Categories) - 1; i >= 0 && name == ""; i-- {
		name = russianName(p.Categories[i])
		fromCategory = name != ""
	}
	return map[string]any{"name": name, "category": fromCategory, "grams": p.grams(), "per100": p.nutrition()}, nil
}
