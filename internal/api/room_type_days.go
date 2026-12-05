package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"
)

// RoomTypeDay - цена и число свободных номеров данного вида на один день.
type RoomTypeDay struct {
	RoomTypeID     int64   `json:"room_type_id"`
	Day            string  `json:"day"` // YYYY-MM-DD
	Price          float64 `json:"price"`
	AvailableCount int     `json:"available_count"`
}

type roomTypeDayCreate struct {
	RoomTypeID     *int64   `json:"room_type_id"`
	Day            *string  `json:"day"`
	Price          *float64 `json:"price"`
	AvailableCount *int     `json:"available_count"`
}

type roomTypeDayUpdate struct {
	Price          *float64 `json:"price"`
	AvailableCount *int     `json:"available_count"`
}

const roomTypeDayCols = `room_type_id, day::text, price::float8, available_count`

func scanRoomTypeDay(row pgx.Row) (RoomTypeDay, error) {
	var d RoomTypeDay
	err := row.Scan(&d.RoomTypeID, &d.Day, &d.Price, &d.AvailableCount)
	return d, err
}

func (s *Server) createRoomTypeDay(w http.ResponseWriter, r *http.Request) {
	var in roomTypeDayCreate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.RoomTypeID == nil || in.Day == nil || in.Price == nil || in.AvailableCount == nil {
		writeError(w, http.StatusBadRequest, "поля room_type_id, day, price и available_count обязательны")
		return
	}
	if _, err := parseDate(*in.Day); err != nil {
		writeError(w, http.StatusBadRequest, "неверная дата (нужен формат YYYY-MM-DD)")
		return
	}
	d, err := scanRoomTypeDay(s.db.QueryRow(r.Context(),
		`INSERT INTO room_type_days (room_type_id, day, price, available_count)
		 VALUES ($1, $2::text::date, $3, $4) RETURNING `+roomTypeDayCols,
		*in.RoomTypeID, *in.Day, *in.Price, *in.AvailableCount))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusCreated, d, err, http.StatusBadRequest)
}

func (s *Server) getRoomTypeDay(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "room_type_id")
	if !ok {
		return
	}
	day, ok := pathDate(w, r, "day")
	if !ok {
		return
	}
	d, err := scanRoomTypeDay(s.db.QueryRow(r.Context(),
		`SELECT `+roomTypeDayCols+` FROM room_type_days WHERE room_type_id = $1 AND day = $2::text::date`, id, day))
	respond(w, http.StatusOK, d, err, http.StatusBadRequest)
}

func (s *Server) updateRoomTypeDay(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "room_type_id")
	if !ok {
		return
	}
	day, ok := pathDate(w, r, "day")
	if !ok {
		return
	}
	var in roomTypeDayUpdate
	if !decodeJSON(w, r, &in) {
		return
	}
	d, err := scanRoomTypeDay(s.db.QueryRow(r.Context(),
		`UPDATE room_type_days SET price = COALESCE($3, price), available_count = COALESCE($4, available_count)
		 WHERE room_type_id = $1 AND day = $2::text::date RETURNING `+roomTypeDayCols,
		id, day, in.Price, in.AvailableCount))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusOK, d, err, http.StatusBadRequest)
}

func (s *Server) deleteRoomTypeDay(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "room_type_id")
	if !ok {
		return
	}
	day, ok := pathDate(w, r, "day")
	if !ok {
		return
	}
	s.deleteRow(w, r, `DELETE FROM room_type_days WHERE room_type_id = $1 AND day = $2::text::date`, true, id, day)
}
