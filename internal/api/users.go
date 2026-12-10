package api

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type User struct {
	ID        int64     `json:"id"`
	Version   int64     `json:"version"`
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

type userUpdate struct {
	Version *int64  `json:"version"`
	Name    *string `json:"name"`
	Email   *string `json:"email"`
	Phone   *string `json:"phone"`
}

const userCols = `id, version, name, email, phone, created_at`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Version, &u.Name, &u.Email, &u.Phone, &u.CreatedAt)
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
	var in userUpdate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Version == nil || *in.Version <= 0 {
		writeError(w, http.StatusBadRequest, "нужно передать положительное поле version")
		return
	}
	u, err := scanUser(s.db.QueryRow(r.Context(),
		`UPDATE users SET name = COALESCE($3, name), email = COALESCE($4, email), phone = COALESCE($5, phone),
		 version = version + 1
		 WHERE id = $1 AND version = $2 RETURNING `+userCols,
		id, *in.Version, in.Name, in.Email, in.Phone))
	s.respondVersioned(w, r, http.StatusOK, u, err, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	s.deleteVersioned(w, r, `DELETE FROM users WHERE id = $1 AND version = $2`,
		`SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, false, id)
}
