package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"hotelbooking/internal/events"
)

type BookingItem struct {
	RoomTypeID int64   `json:"room_type_id"`
	Quantity   int     `json:"quantity"`
	TotalPrice float64 `json:"total_price"` // цена за все ночи и все номера этой позиции
}

type Booking struct {
	ID         int64         `json:"id"`
	UserID     int64         `json:"user_id"`
	CheckIn    string        `json:"check_in"`  // YYYY-MM-DD, день заезда
	CheckOut   string        `json:"check_out"` // YYYY-MM-DD, день выезда (ночь выезда не оплачивается)
	Status     string        `json:"status"`    // active | cancelled
	CreatedAt  time.Time     `json:"created_at"`
	Items      []BookingItem `json:"items"`
	TotalPrice float64       `json:"total_price"`
}

type bookingItemInput struct {
	RoomTypeID int64 `json:"room_type_id"`
	Quantity   int   `json:"quantity"`
}

type bookingInput struct {
	UserID   int64              `json:"user_id"`
	CheckIn  string             `json:"check_in"`
	CheckOut string             `json:"check_out"`
	Items    []bookingItemInput `json:"items"`
}

type bookingUpdate struct {
	Status *string `json:"status"`
}

// querier - то, что умеют и пул соединений, и транзакция.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// reserveSQL атомарно уменьшает число свободных номеров на каждую ночь и возвращает
// количество изменённых строк (должно совпасть с числом ночей) и суммарную цену.
// Условие available_count >= $2 внутри UPDATE - это и есть защита от двойной брони:
// PostgreSQL блокирует строку, и конкурентная транзакция, дождавшись блокировки,
// перепроверит условие уже по обновлённому значению.
const reserveSQL = `
WITH upd AS (
	UPDATE room_type_days
	SET available_count = available_count - $2, version = version + 1
	WHERE room_type_id = $1
	  AND day >= $3::text::date AND day < $4::text::date
	  AND available_count >= $2
	RETURNING price
)
SELECT count(*), (COALESCE(sum(price), 0) * $2)::float8 FROM upd`

func loadBooking(ctx context.Context, q querier, id int64) (Booking, error) {
	var b Booking
	err := q.QueryRow(ctx,
		`SELECT id, user_id, check_in::text, check_out::text, status, created_at FROM bookings WHERE id = $1`, id).
		Scan(&b.ID, &b.UserID, &b.CheckIn, &b.CheckOut, &b.Status, &b.CreatedAt)
	if err != nil {
		return b, err
	}
	rows, err := q.Query(ctx,
		`SELECT room_type_id, quantity, total_price::float8 FROM booking_items WHERE booking_id = $1 ORDER BY room_type_id`, id)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	b.Items = []BookingItem{}
	for rows.Next() {
		var it BookingItem
		if err := rows.Scan(&it.RoomTypeID, &it.Quantity, &it.TotalPrice); err != nil {
			return b, err
		}
		b.Items = append(b.Items, it)
		b.TotalPrice += it.TotalPrice
	}
	b.TotalPrice = math.Round(b.TotalPrice*100) / 100
	return b, rows.Err()
}

func (s *Server) createBooking(w http.ResponseWriter, r *http.Request) {
	var in bookingInput
	if !decodeJSON(w, r, &in) {
		return
	}
	checkIn, err1 := parseDate(in.CheckIn)
	checkOut, err2 := parseDate(in.CheckOut)
	if in.UserID <= 0 || err1 != nil || err2 != nil || !checkOut.After(checkIn) || len(in.Items) == 0 {
		writeError(w, http.StatusBadRequest, "нужны user_id, непустой items и даты YYYY-MM-DD, где check_in < check_out")
		return
	}
	seen := map[int64]bool{}
	for _, it := range in.Items {
		if it.RoomTypeID <= 0 || it.Quantity <= 0 || seen[it.RoomTypeID] {
			writeError(w, http.StatusBadRequest, "в items у каждой позиции нужны уникальный room_type_id и quantity > 0")
			return
		}
		seen[it.RoomTypeID] = true
	}
	// Всегда бронируем в одном порядке, чтобы две конкурентные брони не заблокировали друг друга (deadlock).
	sort.Slice(in.Items, func(i, j int) bool { return in.Items[i].RoomTypeID < in.Items[j].RoomTypeID })
	nights := int(checkOut.Sub(checkIn).Hours() / 24)

	ctx := r.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	defer tx.Rollback(ctx) // после успешного Commit ничего не делает

	var bookingID int64
	err = tx.QueryRow(ctx,
		`INSERT INTO bookings (user_id, check_in, check_out) VALUES ($1, $2::text::date, $3::text::date) RETURNING id`,
		in.UserID, in.CheckIn, in.CheckOut).Scan(&bookingID)
	if err != nil {
		handleDBError(w, err, http.StatusBadRequest) // например, пользователя с таким id нет
		return
	}

	for _, it := range in.Items {
		// Для отсутствующих дат берём ближайший заданный тариф и полный инвентарь.
		// Вставка внутри транзакции позволяет конкурентным запросам использовать общие строки.
		_, err = tx.Exec(ctx, `
			INSERT INTO room_type_days (room_type_id, day, price, available_count)
			SELECT rt.id, dates.day::date, rate.price, rt.total_count
			FROM room_types rt
			CROSS JOIN generate_series($2::date, $3::date - 1, interval '1 day') AS dates(day)
			CROSS JOIN LATERAL (
				SELECT rtd.price
				FROM room_type_days rtd
				WHERE rtd.room_type_id = rt.id
				ORDER BY abs(rtd.day - dates.day::date), rtd.day DESC
				LIMIT 1
			) rate
			WHERE rt.id = $1
			ON CONFLICT (room_type_id, day) DO NOTHING`, it.RoomTypeID, in.CheckIn, in.CheckOut)
		if err != nil {
			handleDBError(w, err, http.StatusBadRequest)
			return
		}
		var changed int
		var total float64
		err = tx.QueryRow(ctx, reserveSQL, it.RoomTypeID, it.Quantity, in.CheckIn, in.CheckOut).Scan(&changed, &total)
		if err != nil {
			handleDBError(w, err, http.StatusBadRequest)
			return
		}
		if changed != nights {
			// На какую-то ночь номеров не хватило (или на эту дату нет данных) - откатываем всю бронь.
			writeError(w, http.StatusConflict,
				fmt.Sprintf("недостаточно свободных номеров вида %d на выбранные даты", it.RoomTypeID))
			return
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO booking_items (booking_id, room_type_id, quantity, total_price) VALUES ($1, $2, $3, $4)`,
			bookingID, it.RoomTypeID, it.Quantity, total)
		if err != nil {
			handleDBError(w, err, http.StatusBadRequest)
			return
		}
	}
	if err := enqueueBookingNotification(ctx, tx, bookingID, "booking.created"); err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	b, err := loadBooking(ctx, s.db, bookingID)
	respond(w, http.StatusCreated, b, err, http.StatusBadRequest)
}

func enqueueBookingNotification(ctx context.Context, tx pgx.Tx, bookingID int64, eventType string) error {
	event := events.BookingNotification{
		Type:          eventType,
		BookingID:     bookingID,
		PaymentMethod: "cash_on_arrival",
		Items:         make([]events.BookingNotificationItem, 0),
	}
	err := tx.QueryRow(ctx, `
			SELECT u.name, u.email, b.check_in::text, b.check_out::text
			FROM bookings b JOIN users u ON u.id = b.user_id
			WHERE b.id = $1`, bookingID).
		Scan(&event.RecipientName, &event.Recipient, &event.CheckIn, &event.CheckOut)
	if err != nil {
		return fmt.Errorf("load booking notification recipient: %w", err)
	}
	rows, err := tx.Query(ctx, `
			SELECT h.name, rt.name, bi.quantity, bi.total_price::float8
			FROM booking_items bi
			JOIN room_types rt ON rt.id = bi.room_type_id
			JOIN hotels h ON h.id = rt.hotel_id
			WHERE bi.booking_id = $1
			ORDER BY rt.id`, bookingID)
	if err != nil {
		return fmt.Errorf("load booking notification items: %w", err)
	}
	for rows.Next() {
		var item events.BookingNotificationItem
		if err := rows.Scan(&item.HotelName, &item.RoomTypeName, &item.Quantity, &item.TotalPrice); err != nil {
			rows.Close()
			return fmt.Errorf("scan booking notification item: %w", err)
		}
		event.Items = append(event.Items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read booking notification items: %w", err)
	}
	rows.Close()
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode booking notification: %w", err)
	}
	_, err = tx.Exec(ctx, `
			INSERT INTO booking_outbox (event_key, event_type, payload)
			VALUES ($1, $2, $3::jsonb)`, fmt.Sprint(bookingID), eventType, payload)
	if err != nil {
		return fmt.Errorf("store booking notification: %w", err)
	}
	return nil
}

func (s *Server) getBooking(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	b, err := loadBooking(r.Context(), s.db, id)
	respond(w, http.StatusOK, b, err, http.StatusBadRequest)
}

func (s *Server) listUserBookings(w http.ResponseWriter, r *http.Request) {
	userID, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "не найдено")
		return
	}
	rows, err := s.db.Query(ctx, `SELECT id FROM bookings WHERE user_id = $1 ORDER BY id DESC`, userID)
	if err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			handleDBError(w, err, http.StatusBadRequest)
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		handleDBError(w, err, http.StatusBadRequest)
		return
	}
	list := []Booking{}
	for _, id := range ids {
		b, err := loadBooking(ctx, s.db, id)
		if err != nil {
			handleDBError(w, err, http.StatusBadRequest)
			return
		}
		list = append(list, b)
	}
	writeJSON(w, http.StatusOK, list)
}

// lockBooking блокирует строку брони до конца транзакции, чтобы две отмены подряд
// не вернули номера в продажу дважды.
func lockBooking(ctx context.Context, tx pgx.Tx, id int64) (status, checkIn, checkOut string, err error) {
	err = tx.QueryRow(ctx,
		`SELECT status, check_in::text, check_out::text FROM bookings WHERE id = $1 FOR UPDATE`, id).
		Scan(&status, &checkIn, &checkOut)
	return
}

// restoreInventory возвращает номера брони в продажу.
func restoreInventory(ctx context.Context, tx pgx.Tx, bookingID int64, checkIn, checkOut string) error {
	rows, err := tx.Query(ctx,
		`SELECT room_type_id, quantity FROM booking_items WHERE booking_id = $1 ORDER BY room_type_id`, bookingID)
	if err != nil {
		return err
	}
	var items []bookingItemInput
	for rows.Next() {
		var it bookingItemInput
		if err := rows.Scan(&it.RoomTypeID, &it.Quantity); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, it := range items {
		tag, err := tx.Exec(ctx,
			`UPDATE room_type_days SET available_count = available_count + $2, version = version + 1
			 WHERE room_type_id = $1 AND day >= $3::text::date AND day < $4::text::date`,
			it.RoomTypeID, it.Quantity, checkIn, checkOut)
		if err != nil {
			return err
		}
		checkInDate, _ := parseDate(checkIn)
		checkOutDate, _ := parseDate(checkOut)
		nights := int(checkOutDate.Sub(checkInDate).Hours() / 24)
		if int(tag.RowsAffected()) != nights {
			return fmt.Errorf("inventory day rows missing for room type %d", it.RoomTypeID)
		}
	}
	return nil
}

// PATCH /bookings/{id} с {"status": "cancelled"} - отмена брони (номера возвращаются в продажу).
func (s *Server) updateBooking(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	var in bookingUpdate
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Status == nil || *in.Status != "cancelled" {
		writeError(w, http.StatusBadRequest, `поддерживается только {"status": "cancelled"}`)
		return
	}

	b, err := s.cancelBooking(r.Context(), id)
	respond(w, http.StatusOK, b, err, http.StatusBadRequest)
}

func (s *Server) cancelBooking(ctx context.Context, id int64) (Booking, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Booking{}, err
	}
	defer tx.Rollback(ctx)

	status, checkIn, checkOut, err := lockBooking(ctx, tx, id)
	if err != nil {
		return Booking{}, err
	}
	if status == "active" {
		if err := restoreInventory(ctx, tx, id, checkIn, checkOut); err != nil {
			return Booking{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE bookings SET status = 'cancelled' WHERE id = $1`, id); err != nil {
			return Booking{}, err
		}
		if err := enqueueBookingNotification(ctx, tx, id, "booking.cancelled"); err != nil {
			return Booking{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Booking{}, err
	}
	return loadBooking(ctx, s.db, id)
}

// DELETE remains as a compatibility alias for cancellation; booking history is retained.
func (s *Server) deleteBooking(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	if _, err := s.cancelBooking(r.Context(), id); err != nil {
		handleDBError(w, err, http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
