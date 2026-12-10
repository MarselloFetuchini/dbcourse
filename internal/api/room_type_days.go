package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"
)

// RoomTypeDay - цена и число свободных номеров данного вида на один день.
type RoomTypeDay struct {
	RoomTypeID     int64   `json:"room_type_id"`
	Version        int64   `json:"version"`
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
	Version        *int64   `json:"version"`
	Price          *float64 `json:"price"`
	AvailableCount *int     `json:"available_count"`
}

const roomTypeDayCols = `room_type_id, version, day::text, price::float8, available_count`

func scanRoomTypeDay(row pgx.Row) (RoomTypeDay, error) {
	var d RoomTypeDay
	err := row.Scan(&d.RoomTypeID, &d.Version, &d.Day, &d.Price, &d.AvailableCount)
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
	if in.Version == nil || *in.Version <= 0 {
		writeError(w, http.StatusBadRequest, "нужно передать положительное поле version")
		return
	}
	d, err := scanRoomTypeDay(s.db.QueryRow(r.Context(),
		`UPDATE room_type_days SET price = COALESCE($4, price), available_count = COALESCE($5, available_count),
		 version = version + 1
		 WHERE room_type_id = $1 AND day = $2::text::date AND version = $3 RETURNING `+roomTypeDayCols,
		id, day, *in.Version, in.Price, in.AvailableCount))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	s.respondVersioned(w, r, http.StatusOK, d, err,
		`SELECT EXISTS (SELECT 1 FROM room_type_days WHERE room_type_id = $1 AND day = $2::text::date)`, id, day)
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
	version, err := expectedVersion(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tag, err := s.db.Exec(r.Context(), `
		DELETE FROM room_type_days AS target
		WHERE target.room_type_id = $1 AND target.day = $2::text::date AND target.version = $3
		  AND NOT EXISTS (
			SELECT 1
			FROM booking_items bi
			JOIN bookings b ON b.id = bi.booking_id
			WHERE bi.room_type_id = target.room_type_id
			  AND b.status = 'active'
			  AND b.check_in <= target.day AND b.check_out > target.day
		  )`, id, day, version)
	if err != nil {
		handleDBError(w, err, http.StatusConflict)
		return
	}
	if tag.RowsAffected() == 0 {
		var exists, booked bool
		if err := s.db.QueryRow(r.Context(), `
			SELECT EXISTS (SELECT 1 FROM room_type_days WHERE room_type_id = $1 AND day = $2::text::date),
				EXISTS (
					SELECT 1 FROM room_type_days d
					JOIN booking_items bi ON bi.room_type_id = d.room_type_id
					JOIN bookings b ON b.id = bi.booking_id
					WHERE d.room_type_id = $1 AND d.day = $2::text::date
					  AND b.status = 'active' AND b.check_in <= d.day AND b.check_out > d.day
				)`, id, day).Scan(&exists, &booked); err != nil {
			handleDBError(w, err, http.StatusConflict)
			return
		}
		if booked {
			writeError(w, http.StatusConflict, "нельзя удалить инвентарь, связанный с активной бронью")
		} else if exists {
			writeError(w, http.StatusConflict, "версия записи изменилась; перечитайте запись и повторите запрос")
		} else {
			writeError(w, http.StatusNotFound, "не найдено")
		}
		return
	}
	s.invalidateHotelSearch(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
