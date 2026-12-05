package api

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type Review struct {
	ID        int64     `json:"id"`
	HotelID   int64     `json:"hotel_id"`
	UserID    int64     `json:"user_id"`
	Rating    int       `json:"rating"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
}

type reviewCreate struct {
	HotelID *int64  `json:"hotel_id"`
	UserID  *int64  `json:"user_id"`
	Rating  *int    `json:"rating"`
	Text    *string `json:"text"`
}

type reviewUpdate struct {
	Rating *int    `json:"rating"`
	Text   *string `json:"text"`
}

const reviewCols = `id, hotel_id, user_id, rating, text, created_at`

func scanReview(row pgx.Row) (Review, error) {
	var v Review
	err := row.Scan(&v.ID, &v.HotelID, &v.UserID, &v.Rating, &v.Text, &v.CreatedAt)
	return v, err
}

func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
	var in reviewCreate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.HotelID == nil || in.UserID == nil || in.Rating == nil {
		writeError(w, http.StatusBadRequest, "поля hotel_id, user_id и rating обязательны")
		return
	}
	v, err := scanReview(s.db.QueryRow(r.Context(),
		`INSERT INTO reviews (hotel_id, user_id, rating, text) VALUES ($1, $2, $3, COALESCE($4, ''))
		 RETURNING `+reviewCols,
		*in.HotelID, *in.UserID, *in.Rating, in.Text))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusCreated, v, err, http.StatusBadRequest)
}

func (s *Server) getReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	v, err := scanReview(s.db.QueryRow(r.Context(), `SELECT `+reviewCols+` FROM reviews WHERE id = $1`, id))
	respond(w, http.StatusOK, v, err, http.StatusBadRequest)
}

func (s *Server) updateReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	var in reviewUpdate
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := scanReview(s.db.QueryRow(r.Context(),
		`UPDATE reviews SET rating = COALESCE($2, rating), text = COALESCE($3, text)
		 WHERE id = $1 RETURNING `+reviewCols,
		id, in.Rating, in.Text))
	if err == nil {
		s.invalidateHotelSearch(r.Context())
	}
	respond(w, http.StatusOK, v, err, http.StatusBadRequest)
}

func (s *Server) deleteReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteRow(w, r, `DELETE FROM reviews WHERE id = $1`, true, id)
}
