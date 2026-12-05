package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	hotelSearchCacheVersionKey = "hotel-search:version"
	hotelSearchCacheTTL        = 30 * time.Second
)

type hotelSearchFilters struct {
	Name      string
	City      string
	MinRating *float64
	MaxRating *float64
	MaxPrice  *float64
}

type hotelSearchResult struct {
	ID                  int64    `json:"id"`
	Name                string   `json:"name"`
	City                string   `json:"city"`
	Address             string   `json:"address"`
	Description         string   `json:"description"`
	AvgRating           *float64 `json:"avg_rating"`
	CheapestPricePerDay *float64 `json:"cheapest_price_per_day"`
}

func parseHotelSearchFilters(values url.Values) (hotelSearchFilters, error) {
	allowed := map[string]bool{
		"name": true, "city": true, "min_rating": true, "max_rating": true, "max_price": true,
	}
	for key, supplied := range values {
		if !allowed[key] {
			return hotelSearchFilters{}, fmt.Errorf("неизвестный параметр: %s", key)
		}
		if len(supplied) != 1 {
			return hotelSearchFilters{}, fmt.Errorf("параметр %s должен быть указан один раз", key)
		}
	}

	filters := hotelSearchFilters{
		Name: strings.TrimSpace(values.Get("name")),
		City: strings.TrimSpace(values.Get("city")),
	}
	var err error
	if filters.MinRating, err = parseOptionalSearchNumber(values, "min_rating", 1, 5); err != nil {
		return hotelSearchFilters{}, err
	}
	if filters.MaxRating, err = parseOptionalSearchNumber(values, "max_rating", 1, 5); err != nil {
		return hotelSearchFilters{}, err
	}
	if filters.MaxPrice, err = parseOptionalSearchNumber(values, "max_price", 0, math.MaxFloat64); err != nil {
		return hotelSearchFilters{}, err
	}
	if filters.MinRating != nil && filters.MaxRating != nil && *filters.MinRating > *filters.MaxRating {
		return hotelSearchFilters{}, fmt.Errorf("min_rating не может быть больше max_rating")
	}
	return filters, nil
}

func parseOptionalSearchNumber(values url.Values, key string, min, max float64) (*float64, error) {
	value := strings.TrimSpace(values.Get(key))
	if value == "" {
		return nil, nil
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < min || number > max {
		if key == "max_price" {
			return nil, fmt.Errorf("параметр max_price должен быть неотрицательным числом")
		}
		return nil, fmt.Errorf("параметр %s должен быть числом от %s до %s", key,
			strconv.FormatFloat(min, 'f', -1, 64), strconv.FormatFloat(max, 'f', -1, 64))
	}
	return &number, nil
}

func (f hotelSearchFilters) cacheKey() string {
	values := url.Values{}
	if f.Name != "" {
		values.Set("name", strings.ToLower(f.Name))
	}
	if f.City != "" {
		values.Set("city", strings.ToLower(f.City))
	}
	if f.MinRating != nil {
		values.Set("min_rating", strconv.FormatFloat(*f.MinRating, 'f', -1, 64))
	}
	if f.MaxRating != nil {
		values.Set("max_rating", strconv.FormatFloat(*f.MaxRating, 'f', -1, 64))
	}
	if f.MaxPrice != nil {
		values.Set("max_price", strconv.FormatFloat(*f.MaxPrice, 'f', -1, 64))
	}
	sum := sha256.Sum256([]byte(values.Encode()))
	return "hotel-search:v1:" + hex.EncodeToString(sum[:])
}

func (s *Server) invalidateHotelSearch(ctx context.Context) {
	if err := s.redis.Incr(ctx, hotelSearchCacheVersionKey).Err(); err != nil {
		log.Printf("invalidate hotel search cache: %v", err)
	}
}

func (s *Server) searchHotels(w http.ResponseWriter, r *http.Request) {
	filters, err := parseHotelSearchFilters(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	version, cacheAvailable := s.hotelSearchCacheVersion(r.Context())
	cacheKey := filters.cacheKey() + ":" + version
	if cacheAvailable {
		cached, err := s.redis.Get(r.Context(), cacheKey).Bytes()
		if err == nil {
			var hotels []hotelSearchResult
			if err := json.Unmarshal(cached, &hotels); err == nil {
				writeJSON(w, http.StatusOK, hotels)
				return
			} else {
				log.Printf("decode hotel search cache: %v", err)
				if err := s.redis.Del(r.Context(), cacheKey).Err(); err != nil {
					log.Printf("delete invalid hotel search cache entry: %v", err)
				}
			}
		} else if err != redis.Nil {
			log.Printf("read hotel search cache: %v", err)
		}
	}

	hotels, err := s.queryHotels(r.Context(), filters)
	if err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	if cacheAvailable {
		encoded, err := json.Marshal(hotels)
		if err != nil {
			log.Printf("encode hotel search cache: %v", err)
		} else if err := s.redis.Set(r.Context(), cacheKey, encoded, hotelSearchCacheTTL).Err(); err != nil {
			log.Printf("write hotel search cache: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, hotels)
}

func (s *Server) hotelSearchCacheVersion(ctx context.Context) (string, bool) {
	version, err := s.redis.Get(ctx, hotelSearchCacheVersionKey).Result()
	if err == redis.Nil {
		return "0", true
	}
	if err != nil {
		log.Printf("read hotel search cache version: %v", err)
		return "", false
	}
	return version, true
}

func (s *Server) queryHotels(ctx context.Context, filters hotelSearchFilters) ([]hotelSearchResult, error) {
	args := make([]any, 0, 5)
	addArg := func(value any) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args))
	}
	conditions := make([]string, 0, 5)
	orderBy := make([]string, 0, 2)

	if filters.Name != "" {
		param := addArg(filters.Name)
		conditions = append(conditions, "lower(h.name) % lower("+param+")")
		orderBy = append(orderBy, "similarity(lower(h.name), lower("+param+")) DESC")
	}
	if filters.City != "" {
		param := addArg(filters.City)
		conditions = append(conditions, "lower(h.city) % lower("+param+")")
		orderBy = append(orderBy, "similarity(lower(h.city), lower("+param+")) DESC")
	}
	if filters.MinRating != nil {
		conditions = append(conditions, "hr.avg_rating >= "+addArg(*filters.MinRating))
	}
	if filters.MaxRating != nil {
		conditions = append(conditions, "hr.avg_rating <= "+addArg(*filters.MaxRating))
	}
	if filters.MaxPrice != nil {
		conditions = append(conditions, "hp.cheapest_price_per_day <= "+addArg(*filters.MaxPrice))
	}
	orderBy = append(orderBy, "h.id")

	query := `WITH hotel_ratings AS (
		SELECT hotel_id, avg(rating)::float8 AS avg_rating
		FROM reviews
		GROUP BY hotel_id
	), hotel_prices AS (
		SELECT rt.hotel_id, min(rtd.price)::float8 AS cheapest_price_per_day
		FROM room_types rt
		JOIN room_type_days rtd ON rtd.room_type_id = rt.id
		GROUP BY rt.hotel_id
	)
	SELECT h.id, h.name, h.city, h.address, h.description,
		hr.avg_rating, hp.cheapest_price_per_day
	FROM hotels h
	LEFT JOIN hotel_ratings hr ON hr.hotel_id = h.id
	LEFT JOIN hotel_prices hp ON hp.hotel_id = h.id`
	if len(conditions) != 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY " + strings.Join(orderBy, ", ")

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hotels := make([]hotelSearchResult, 0)
	for rows.Next() {
		var hotel hotelSearchResult
		if err := rows.Scan(
			&hotel.ID, &hotel.Name, &hotel.City, &hotel.Address, &hotel.Description,
			&hotel.AvgRating, &hotel.CheapestPricePerDay,
		); err != nil {
			return nil, err
		}
		hotels = append(hotels, hotel)
	}
	return hotels, rows.Err()
}
