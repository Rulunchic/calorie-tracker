package main

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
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

func (c *catalog) search(_ http.ResponseWriter, r *http.Request, _ int64) (any, error) {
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

	endpoint := "https://search.openfoodfacts.org/search?q=" + url.QueryEscape(query) + "&page_size=24&fields=code,product_name,nutriments,brands"
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Ration/1.0 (personal food diary)")
	client := http.Client{Timeout: 10 * time.Second}
	unavailable := failure{502, "Каталог временно недоступен. Попробуйте ещё раз или введите КБЖУ вручную."}
	resp, err := client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, unavailable
	}
	foods, err := parseFoods(resp.Body)
	if err != nil {
		return nil, unavailable
	}
	c.mu.Lock()
	c.cache[query] = foods
	c.mu.Unlock()
	return foods, nil
}

func parseFoods(body io.Reader) ([]Food, error) {
	var result struct {
		Hits []struct {
			Name   string              `json:"product_name"`
			Brands []string            `json:"brands"`
			Values map[string]*float64 `json:"nutriments"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 2<<20)).Decode(&result); err != nil {
		return nil, err
	}
	foods := []Food{}
	seen := make(map[Food]bool)
	for _, hit := range result.Hits {
		values := hit.Values
		kcal, p, f, c := values["energy-kcal_100g"], values["proteins_100g"], values["fat_100g"], values["carbohydrates_100g"]
		name := strings.TrimSpace(hit.Name)
		if name == "" || kcal == nil || p == nil || f == nil || c == nil {
			continue
		}
		if len(hit.Brands) > 0 {
			brand := strings.TrimPrefix(hit.Brands[0], "xx:")
			if !strings.Contains(strings.ToLower(name), strings.ToLower(brand)) {
				name += " · " + brand
			}
		}
		food := Food{name, Nutrition{catalogValue(*kcal), catalogValue(*p), catalogValue(*f), catalogValue(*c)}}
		if food.valid() && !seen[food] {
			foods = append(foods, food)
			seen[food] = true
		}
	}
	return foods, nil
}

// Remove floating-point artifacts in the source before showing editable values.
func catalogValue(v float64) float64 {
	return math.Round(v*10000) / 10000
}
