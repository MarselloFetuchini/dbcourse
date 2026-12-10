// Пакет api содержит HTTP-обработчики REST API.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	db         *pgxpool.Pool
	redis      *redis.Client
	adminToken string
}

func New(db *pgxpool.Pool, cache *redis.Client, adminToken string) *Server {
	return &Server{db: db, redis: cache, adminToken: adminToken}
}

// Routes регистрирует все руты. Формат "МЕТОД /путь/{параметр}" поддерживается в Go 1.22+.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /users", s.adminOnly(s.createUser))
	mux.HandleFunc("GET /users/{id}", s.getUser)
	mux.HandleFunc("PATCH /users/{id}", s.adminOnly(s.updateUser))
	mux.HandleFunc("DELETE /users/{id}", s.adminOnly(s.deleteUser))
	mux.HandleFunc("GET /users/{id}/bookings", s.listUserBookings)

	mux.HandleFunc("POST /hotels", s.adminOnly(s.createHotel))
	mux.HandleFunc("GET /hotels", s.searchHotels)
	mux.HandleFunc("GET /hotels/{id}", s.getHotel)
	mux.HandleFunc("GET /hotels/{id}/availability", s.getHotelAvailability)
	mux.HandleFunc("PATCH /hotels/{id}", s.adminOnly(s.updateHotel))
	mux.HandleFunc("DELETE /hotels/{id}", s.adminOnly(s.deleteHotel))

	mux.HandleFunc("POST /room-types", s.adminOnly(s.createRoomType))
	mux.HandleFunc("GET /room-types/{id}", s.getRoomType)
	mux.HandleFunc("PATCH /room-types/{id}", s.adminOnly(s.updateRoomType))
	mux.HandleFunc("DELETE /room-types/{id}", s.adminOnly(s.deleteRoomType))

	mux.HandleFunc("POST /room-type-days", s.adminOnly(s.createRoomTypeDay))
	mux.HandleFunc("GET /room-type-days/{room_type_id}/{day}", s.getRoomTypeDay)
	mux.HandleFunc("PATCH /room-type-days/{room_type_id}/{day}", s.adminOnly(s.updateRoomTypeDay))
	mux.HandleFunc("DELETE /room-type-days/{room_type_id}/{day}", s.adminOnly(s.deleteRoomTypeDay))

	mux.HandleFunc("POST /reviews", s.adminOnly(s.createReview))
	mux.HandleFunc("GET /reviews/{id}", s.getReview)
	mux.HandleFunc("PATCH /reviews/{id}", s.adminOnly(s.updateReview))
	mux.HandleFunc("DELETE /reviews/{id}", s.adminOnly(s.deleteReview))

	mux.HandleFunc("POST /bookings", s.createBooking)
	mux.HandleFunc("GET /bookings/{id}", s.getBooking)
	mux.HandleFunc("PATCH /bookings/{id}", s.updateBooking)
	mux.HandleFunc("DELETE /bookings/{id}", s.deleteBooking)

	return mux
}

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminToken == "" {
			writeError(w, http.StatusServiceUnavailable, "административный доступ не настроен")
			return
		}
		const prefix = "Bearer "
		header := r.Header.Get("Authorization")
		if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
			writeError(w, http.StatusUnauthorized, "требуется административный токен")
			return
		}
		token := header[len(prefix):]
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.adminToken)) != 1 {
			writeError(w, http.StatusUnauthorized, "неверный административный токен")
			return
		}
		next(w, r)
	}
}

func expectedVersion(r *http.Request) (int64, error) {
	values := r.URL.Query()
	versionValues, ok := values["version"]
	if !ok || len(values) != 1 || len(versionValues) != 1 {
		return 0, errors.New("нужно передать единственный query-параметр version")
	}
	version, err := strconv.ParseInt(versionValues[0], 10, 64)
	if err != nil || version <= 0 {
		return 0, errors.New("version должен быть положительным целым числом")
	}
	return version, nil
}

func (s *Server) respondVersioned(w http.ResponseWriter, r *http.Request, status int, value any, err error, existsQuery string, args ...any) {
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if checkErr := s.db.QueryRow(r.Context(), existsQuery, args...).Scan(&exists); checkErr != nil {
			handleDBError(w, checkErr, http.StatusBadRequest)
			return
		}
		if exists {
			writeError(w, http.StatusConflict, "версия записи изменилась; перечитайте запись и повторите запрос")
		} else {
			writeError(w, http.StatusNotFound, "не найдено")
		}
		return
	}
	respond(w, status, value, err, http.StatusBadRequest)
}

func (s *Server) deleteVersioned(w http.ResponseWriter, r *http.Request, deleteQuery, existsQuery string, invalidateHotelSearch bool, args ...any) {
	version, err := expectedVersion(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	args = append(args, version)
	tag, err := s.db.Exec(r.Context(), deleteQuery, args...)
	if err != nil {
		handleDBError(w, err, http.StatusConflict)
		return
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := s.db.QueryRow(r.Context(), existsQuery, args[:len(args)-1]...).Scan(&exists); err != nil {
			handleDBError(w, err, http.StatusConflict)
			return
		}
		if exists {
			writeError(w, http.StatusConflict, "версия записи изменилась; перечитайте запись и повторите запрос")
		} else {
			writeError(w, http.StatusNotFound, "не найдено")
		}
		return
	}
	if invalidateHotelSearch {
		s.invalidateHotelSearch(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}

// decodeJSON читает тело запроса. Неизвестные поля считаются ошибкой (400).
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "неверный формат JSON: "+err.Error())
		return false
	}
	return true
}

func pathInt(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "неверный идентификатор: "+name)
		return 0, false
	}
	return id, true
}

func pathDate(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	s := r.PathValue(name)
	if _, err := parseDate(s); err != nil {
		writeError(w, http.StatusBadRequest, "неверная дата (нужен формат YYYY-MM-DD): "+name)
		return "", false
	}
	return s, true
}

func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

func blank(p *string) bool {
	return p == nil || strings.TrimSpace(*p) == ""
}

// handleDBError переводит ошибку БД в HTTP-ответ.
// fkStatus - какой код вернуть при нарушении внешнего ключа:
// при создании записи с несуществующей ссылкой это 400, при удалении записи, на которую ещё ссылаются, - 409.
func handleDBError(w http.ResponseWriter, err error, fkStatus int) {
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "не найдено")
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			writeError(w, http.StatusConflict, "такая запись уже существует")
			return
		case "23503": // foreign_key_violation
			writeError(w, fkStatus, "нарушена связь с другой записью")
			return
		case "23502", "23514", "22P02", "22007", "22008", "22003", "22001":
			// not null, check, неверный формат/диапазон значения
			writeError(w, http.StatusBadRequest, "некорректные данные: "+pgErr.Message)
			return
		}
	}
	log.Printf("db error: %v", err)
	writeError(w, http.StatusInternalServerError, "внутренняя ошибка сервера")
}

// respond отправляет значение v с кодом okStatus или ошибку, если err != nil.
func respond(w http.ResponseWriter, okStatus int, v any, err error, fkStatus int) {
	if err != nil {
		handleDBError(w, err, fkStatus)
		return
	}
	writeJSON(w, okStatus, v)
}

// deleteRow выполняет DELETE и возвращает 204 или 404, если ничего не удалено.
func (s *Server) deleteRow(w http.ResponseWriter, r *http.Request, query string, invalidateHotelSearch bool, args ...any) {
	tag, err := s.db.Exec(r.Context(), query, args...)
	if err != nil {
		handleDBError(w, err, http.StatusConflict)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "не найдено")
		return
	}
	if invalidateHotelSearch {
		s.invalidateHotelSearch(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}
