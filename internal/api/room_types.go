package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"
)

type RoomType struct {
	ID          int64  `json:"id"`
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
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Capacity    *int    `json:"capacity"`
	TotalCount  *int    `json:"total_count"`
}

const roomTypeCols = `id, hotel_id, name, description, capacity, total_count`

func scanRoomType(row pgx.Row) (RoomType, error) {
	var t RoomType
	err := row.Scan(&t.ID, &t.HotelID, &t.Name, &t.Description, &t.Capacity, &t.TotalCount)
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
	t, err := scanRoomType(s.db.QueryRow(r.Context(),
		`UPDATE room_types SET
			name = COALESCE($2, name),
			description = COALESCE($3, description),
			capacity = COALESCE($4, capacity),
			total_count = COALESCE($5, total_count)
		 WHERE id = $1 RETURNING `+roomTypeCols,
		id, in.Name, in.Description, in.Capacity, in.TotalCount))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusOK, t, err, http.StatusBadRequest)
}

func (s *Server) deleteRoomType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteRow(w, r, `DELETE FROM room_types WHERE id = $1`, true, id)
}
