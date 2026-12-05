package api

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type Hotel struct {
	ID          int64      `json:"id"`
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

// Средняя оценка считается на лету из таблицы reviews.
const hotelCols = `h.id, h.name, h.city, h.address, h.description,
	(SELECT avg(r.rating)::float8 FROM reviews r WHERE r.hotel_id = h.id), h.created_at`

func scanHotel(row pgx.Row) (Hotel, error) {
	var h Hotel
	err := row.Scan(&h.ID, &h.Name, &h.City, &h.Address, &h.Description, &h.AvgRating, &h.CreatedAt)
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
	var in hotelInput
	if !decodeJSON(w, r, &in) {
		return
	}
	h, err := scanHotel(s.db.QueryRow(r.Context(),
		`WITH h AS (
			UPDATE hotels SET
				name = COALESCE($2, name),
				city = COALESCE($3, city),
				address = COALESCE($4, address),
				description = COALESCE($5, description)
			WHERE id = $1 RETURNING *
		) SELECT `+hotelCols+` FROM h`,
		id, in.Name, in.City, in.Address, in.Description))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusOK, h, err, http.StatusBadRequest)
}

func (s *Server) deleteHotel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteRow(w, r, `DELETE FROM hotels WHERE id = $1`, true, id)
}
