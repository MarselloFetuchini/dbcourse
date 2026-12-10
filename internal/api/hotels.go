package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
)

type Hotel struct {
	ID          int64      `json:"id"`
	Version     int64      `json:"version"`
	Name        string     `json:"name"`
	City        string     `json:"city"`
	Address     string     `json:"address"`
	Description string     `json:"description"`
	AvgRating   *float64   `json:"avg_rating"` // null, если отзывов ещё нет
	CreatedAt   time.Time  `json:"created_at"`
	RoomTypes   []RoomType `json:"room_types,omitempty"` // заполняется только в карточке отеля
}

type hotelInput struct {
	Name        *string `json:"name"`
	City        *string `json:"city"`
	Address     *string `json:"address"`
	Description *string `json:"description"`
}

type hotelUpdate struct {
	Version     *int64  `json:"version"`
	Name        *string `json:"name"`
	City        *string `json:"city"`
	Address     *string `json:"address"`
	Description *string `json:"description"`
}

type RoomTypeAvailability struct {
	RoomTypeID     int64    `json:"room_type_id"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Capacity       int      `json:"capacity"`
	AvailableCount int      `json:"available_count"`
	Price          *float64 `json:"price"`
}

// Средняя оценка считается на лету из таблицы reviews.
const hotelCols = `h.id, h.version, h.name, h.city, h.address, h.description,
	(SELECT avg(r.rating)::float8 FROM reviews r WHERE r.hotel_id = h.id), h.created_at`

func scanHotel(row pgx.Row) (Hotel, error) {
	var h Hotel
	err := row.Scan(&h.ID, &h.Version, &h.Name, &h.City, &h.Address, &h.Description, &h.AvgRating, &h.CreatedAt)
	return h, err
}

func (s *Server) createHotel(w http.ResponseWriter, r *http.Request) {
	var in hotelInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if blank(in.Name) || blank(in.City) || blank(in.Address) {
		writeError(w, http.StatusBadRequest, "поля name, city и address обязательны")
		return
	}
	h, err := scanHotel(s.db.QueryRow(r.Context(),
		`WITH h AS (
			INSERT INTO hotels (name, city, address, description)
			VALUES ($1, $2, $3, COALESCE($4, '')) RETURNING *
		) SELECT `+hotelCols+` FROM h`,
		*in.Name, *in.City, *in.Address, in.Description))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusCreated, h, err, http.StatusBadRequest)
}

// Карточка отеля: название, адрес, описание и существующие виды номеров.
func (s *Server) getHotel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	h, err := scanHotel(s.db.QueryRow(r.Context(), `SELECT `+hotelCols+` FROM hotels h WHERE h.id = $1`, id))
	if err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	h.RoomTypes, err = s.roomTypesOfHotel(r.Context(), id)
	respond(w, http.StatusOK, h, err, http.StatusBadRequest)
}

func (s *Server) getHotelAvailability(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	date, err := parseAvailabilityDate(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	var hotelExists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hotels WHERE id = $1)`, id).Scan(&hotelExists); err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	if !hotelExists {
		writeError(w, http.StatusNotFound, "не найдено")
		return
	}

	rows, err := s.db.Query(ctx, `
		SELECT rt.id, rt.name, rt.description, rt.capacity,
			COALESCE(daily.available_count, rt.total_count), rate.price::float8
		FROM room_types rt
		LEFT JOIN room_type_days daily ON daily.room_type_id = rt.id AND daily.day = $2::text::date
		LEFT JOIN LATERAL (
			SELECT rtd.price
			FROM room_type_days rtd
			WHERE rtd.room_type_id = rt.id
			ORDER BY abs(rtd.day - $2::text::date), rtd.day DESC
			LIMIT 1
		) rate ON true
		WHERE rt.hotel_id = $1
		ORDER BY rt.id`, id, date)
	if err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	defer rows.Close()
	availability := make([]RoomTypeAvailability, 0)
	for rows.Next() {
		var item RoomTypeAvailability
		if err := rows.Scan(&item.RoomTypeID, &item.Name, &item.Description, &item.Capacity, &item.AvailableCount, &item.Price); err != nil {
			handleDBError(w, err, http.StatusBadRequest)
			return
		}
		availability = append(availability, item)
	}
	if err := rows.Err(); err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, availability)
}

func parseAvailabilityDate(values url.Values) (string, error) {
	dateValues, exists := values["date"]
	if !exists || len(values) != 1 || len(dateValues) != 1 {
		return "", fmt.Errorf("укажите единственный параметр date в формате YYYY-MM-DD")
	}
	if _, err := parseDate(dateValues[0]); err != nil {
		return "", fmt.Errorf("неверная дата (нужен формат YYYY-MM-DD)")
	}
	return dateValues[0], nil
}

func (s *Server) roomTypesOfHotel(ctx context.Context, hotelID int64) ([]RoomType, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roomTypeCols+` FROM room_types WHERE hotel_id = $1 ORDER BY id`, hotelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RoomType{}
	for rows.Next() {
		t, err := scanRoomType(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (s *Server) updateHotel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	var in hotelUpdate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Version == nil || *in.Version <= 0 {
		writeError(w, http.StatusBadRequest, "нужно передать положительное поле version")
		return
	}
	h, err := scanHotel(s.db.QueryRow(r.Context(),
		`WITH h AS (
			UPDATE hotels SET
				name = COALESCE($3, name),
				city = COALESCE($4, city),
				address = COALESCE($5, address),
				description = COALESCE($6, description),
				version = version + 1
			WHERE id = $1 AND version = $2 RETURNING *
		) SELECT `+hotelCols+` FROM h`,
		id, *in.Version, in.Name, in.City, in.Address, in.Description))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	s.respondVersioned(w, r, http.StatusOK, h, err, `SELECT EXISTS (SELECT 1 FROM hotels WHERE id = $1)`, id)
}

func (s *Server) deleteHotel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteVersioned(w, r, `DELETE FROM hotels WHERE id = $1 AND version = $2`,
		`SELECT EXISTS (SELECT 1 FROM hotels WHERE id = $1)`, true, id)
}
