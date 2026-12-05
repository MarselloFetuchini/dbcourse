package api

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Phone     *string   `json:"phone"`
	CreatedAt time.Time `json:"created_at"`
}

// Указатели в входных структурах позволяют отличить "поле не передали" (nil) от "передали пустое значение".
type userInput struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
	Phone *string `json:"phone"`
}

const userCols = `id, name, email, phone, created_at`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &u.CreatedAt)
	return u, err
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in userInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if blank(in.Name) || blank(in.Email) {
		writeError(w, http.StatusBadRequest, "поля name и email обязательны")
		return
	}
	u, err := scanUser(s.db.QueryRow(r.Context(),
		`INSERT INTO users (name, email, phone) VALUES ($1, $2, $3) RETURNING `+userCols,
		*in.Name, *in.Email, in.Phone))
	respond(w, http.StatusCreated, u, err, http.StatusBadRequest)
}

func (s *Server) getUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	u, err := scanUser(s.db.QueryRow(r.Context(), `SELECT `+userCols+` FROM users WHERE id = $1`, id))
	respond(w, http.StatusOK, u, err, http.StatusBadRequest)
}

// Частичное обновление: COALESCE($n, колонка) оставляет старое значение, если поле не передано.
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	var in userInput
	if !decodeJSON(w, r, &in) {
		return
	}
	u, err := scanUser(s.db.QueryRow(r.Context(),
		`UPDATE users SET name = COALESCE($2, name), email = COALESCE($3, email), phone = COALESCE($4, phone)
		 WHERE id = $1 RETURNING `+userCols,
		id, in.Name, in.Email, in.Phone))
	respond(w, http.StatusOK, u, err, http.StatusBadRequest)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteRow(w, r, `DELETE FROM users WHERE id = $1`, false, id)
}
