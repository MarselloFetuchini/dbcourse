package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/segmentio/kafka-go"
)

type BookingNotificationItem struct {
	HotelName    string  `json:"hotel_name"`
	RoomTypeName string  `json:"room_type_name"`
	Quantity     int     `json:"quantity"`
	TotalPrice   float64 `json:"total_price"`
}

type BookingNotification struct {
	Type          string                    `json:"type"`
	BookingID     int64                     `json:"booking_id"`
	RecipientName string                    `json:"recipient_name"`
	Recipient     string                    `json:"recipient_email"`
	CheckIn       string                    `json:"check_in"`
	CheckOut      string                    `json:"check_out"`
	PaymentMethod string                    `json:"payment_method"`
	Items         []BookingNotificationItem `json:"items"`
}

func FormatNotification(event BookingNotification) string {
	action := "подтверждено"
	if event.Type == "booking.cancelled" {
		action = "отменено"
	}
	text := fmt.Sprintf("Здравствуйте, %s! Бронирование №%d %s. Даты: %s — %s. Оплата: наличными при заселении.",
		event.RecipientName, event.BookingID, action, event.CheckIn, event.CheckOut)
	for _, item := range event.Items {
		text += fmt.Sprintf(" %s — %s, номеров: %d, стоимость: %.2f.",
			item.HotelName, item.RoomTypeName, item.Quantity, item.TotalPrice)
	}
	return text
}

type Publisher struct {
	db     *pgxpool.Pool
	writer *kafka.Writer
}

func NewPublisher(db *pgxpool.Pool, brokers []string, topic string) *Publisher {
	return &Publisher{
		db: db,
		writer: &kafka.Writer{
			Addr:         kafka.TCP(brokers...),
			Topic:        topic,
			Balancer:     &kafka.Hash{},
			RequiredAcks: kafka.RequireAll,
			Async:        false,
			WriteTimeout: 10 * time.Second,
		},
	}
}

func (p *Publisher) Close() error {
	return p.writer.Close()
}

// Run повторяет публикацию ожидающих outbox-событий до остановки процесса.
func (p *Publisher) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		published, err := p.publishBatch(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("publish booking outbox: %v", err)
		}
		if published == 100 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *Publisher) publishBatch(ctx context.Context) (int, error) {
	published := 0
	for published < 100 {
		tx, err := p.db.Begin(ctx)
		if err != nil {
			return published, fmt.Errorf("begin outbox transaction: %w", err)
		}
		var id int64
		var key string
		var payload []byte
		err = tx.QueryRow(ctx, `
			SELECT id, event_key, payload
			FROM booking_outbox
			WHERE published_at IS NULL
			ORDER BY id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
			`).Scan(&id, &key, &payload)
		if err != nil {
			_ = tx.Rollback(ctx)
			if err == pgx.ErrNoRows {
				return published, nil
			}
			return published, fmt.Errorf("read pending outbox event: %w", err)
		}
		if err := p.writer.WriteMessages(ctx, kafka.Message{Key: []byte(key), Value: payload}); err != nil {
			_ = tx.Rollback(ctx)
			return published, fmt.Errorf("write Kafka event %d: %w", id, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE booking_outbox SET published_at = now() WHERE id = $1`, id); err != nil {
			_ = tx.Rollback(ctx)
			return published, fmt.Errorf("mark outbox event %d published: %w", id, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return published, fmt.Errorf("commit outbox event %d: %w", id, err)
		}
		published++
	}
	return published, nil
}

func DecodeNotification(payload []byte) (BookingNotification, error) {
	var event BookingNotification
	if err := json.Unmarshal(payload, &event); err != nil {
		return event, err
	}
	if event.BookingID <= 0 || event.Recipient == "" || (event.Type != "booking.created" && event.Type != "booking.cancelled") {
		return event, fmt.Errorf("invalid booking notification event")
	}
	return event, nil
}
