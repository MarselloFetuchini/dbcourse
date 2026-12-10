package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"
)

type RoomType struct {
	ID          int64  `json:"id"`
	Version     int64  `json:"version"`
	HotelID     int64  `json:"hotel_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Capacity    int    `json:"capacity"`
	TotalCount  int    `json:"total_count"`
}

type roomTypeCreate struct {
	HotelID     *int64  `json:"hotel_id"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Capacity    *int    `json:"capacity"`
	TotalCount  *int    `json:"total_count"`
}

// hotel_id менять нельзя, поэтому в структуре для обновления его нет:
// если клиент его пришлёт, получит 400 (неизвестное поле).
type roomTypeUpdate struct {
	Version     *int64  `json:"version"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Capacity    *int    `json:"capacity"`
	TotalCount  *int    `json:"total_count"`
}

const roomTypeCols = `id, version, hotel_id, name, description, capacity, total_count`

func scanRoomType(row pgx.Row) (RoomType, error) {
	var t RoomType
	err := row.Scan(&t.ID, &t.Version, &t.HotelID, &t.Name, &t.Description, &t.Capacity, &t.TotalCount)
	return t, err
}

func (s *Server) createRoomType(w http.ResponseWriter, r *http.Request) {
	var in roomTypeCreate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.HotelID == nil || blank(in.Name) || in.Capacity == nil || in.TotalCount == nil {
		writeError(w, http.StatusBadRequest, "поля hotel_id, name, capacity и total_count обязательны")
		return
	}
	t, err := scanRoomType(s.db.QueryRow(r.Context(),
		`INSERT INTO room_types (hotel_id, name, description, capacity, total_count)
		 VALUES ($1, $2, COALESCE($3, ''), $4, $5) RETURNING `+roomTypeCols,
		*in.HotelID, *in.Name, in.Description, *in.Capacity, *in.TotalCount))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusCreated, t, err, http.StatusBadRequest)
}

func (s *Server) getRoomType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	t, err := scanRoomType(s.db.QueryRow(r.Context(), `SELECT `+roomTypeCols+` FROM room_types WHERE id = $1`, id))
	respond(w, http.StatusOK, t, err, http.StatusBadRequest)
}

func (s *Server) updateRoomType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	var in roomTypeUpdate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Version == nil || *in.Version <= 0 {
		writeError(w, http.StatusBadRequest, "нужно передать положительное поле version")
		return
	}
	t, err := scanRoomType(s.db.QueryRow(r.Context(),
		`UPDATE room_types SET
			name = COALESCE($3, name),
			description = COALESCE($4, description),
			capacity = COALESCE($5, capacity),
			total_count = COALESCE($6, total_count),
			version = version + 1
		 WHERE id = $1 AND version = $2 RETURNING `+roomTypeCols,
		id, *in.Version, in.Name, in.Description, in.Capacity, in.TotalCount))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	s.respondVersioned(w, r, http.StatusOK, t, err, `SELECT EXISTS (SELECT 1 FROM room_types WHERE id = $1)`, id)
}

func (s *Server) deleteRoomType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteVersioned(w, r, `DELETE FROM room_types WHERE id = $1 AND version = $2`,
		`SELECT EXISTS (SELECT 1 FROM room_types WHERE id = $1)`, true, id)
}
