package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/segmentio/kafka-go"
	"hotelbooking/internal/events"
)

func main() {
	brokers := splitCSV(envOr("KAFKA_BROKERS", "localhost:9092"))
	topic := envOr("KAFKA_TOPIC", "booking-events")
	groupID := envOr("KAFKA_GROUP_ID", "hotel-notifications")
	if len(brokers) == 0 || topic == "" || groupID == "" {
		log.Fatal("KAFKA_BROKERS, KAFKA_TOPIC и KAFKA_GROUP_ID должны быть заданы")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:        brokers,
		Topic:          topic,
		GroupID:        groupID,
		MinBytes:       1,
		MaxBytes:       10e6,
		CommitInterval: 0,
	})
	defer func() {
		if err := reader.Close(); err != nil {
			log.Printf("close Kafka reader: %v", err)
		}
	}()

	for {
		message, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("fetch Kafka booking event: %v", err)
			if !waitForRetry(ctx) {
				return
			}
			continue
		}
		event, err := events.DecodeNotification(message.Value)
		if err != nil {
			log.Printf("invalid booking event at partition %d offset %d: %v", message.Partition, message.Offset, err)
			if commitErr := reader.CommitMessages(ctx, message); commitErr != nil && ctx.Err() == nil {
				log.Printf("commit invalid booking event: %v", commitErr)
			}
			continue
		}
		log.Printf("notification to %s <%s>: %s", event.RecipientName, event.Recipient, events.FormatNotification(event))
		if err := reader.CommitMessages(ctx, message); err != nil && ctx.Err() == nil {
			log.Printf("commit booking event %d: %v", event.BookingID, err)
		}
	}
}

func waitForRetry(ctx context.Context) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func envOr(key, def string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return def
}
