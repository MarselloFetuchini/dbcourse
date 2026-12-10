package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"hotelbooking/internal/api"
	"hotelbooking/internal/events"
	"hotelbooking/migrations"
)

func main() {
	// Использование:
	//   api migrate -db-dsn "postgres://..."   применить миграции
	//   api serve   -db-dsn "postgres://..."   запустить HTTP-сервер (команда по умолчанию)
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dsn := fs.String("db-dsn", os.Getenv("DATABASE_URL"), "строка подключения к PostgreSQL (или переменная окружения DATABASE_URL)")
	redisURL := fs.String("redis-url", envOr("REDIS_URL", "redis://localhost:6379/0"), "строка подключения к Redis (или переменная окружения REDIS_URL)")
	addr := fs.String("addr", envOr("ADDR", ":8080"), "адрес HTTP-сервера (или переменная окружения ADDR)")
	kafkaBrokers := fs.String("kafka-brokers", envOr("KAFKA_BROKERS", "localhost:9092"), "адреса Kafka brokers")
	kafkaTopic := fs.String("kafka-topic", envOr("KAFKA_TOPIC", "booking-events"), "топик событий бронирования")
	adminToken := os.Getenv("ADMIN_TOKEN")
	fs.Parse(args)

	if *dsn == "" {
		log.Fatal("не задана строка подключения: используйте флаг -db-dsn или переменную DATABASE_URL")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, *dsn)
	if err != nil {
		log.Fatalf("подключение к БД: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatalf("БД недоступна: %v", err)
	}

	switch cmd {
	case "migrate":
		if err := migrations.Run(ctx, pool); err != nil {
			log.Fatalf("миграции: %v", err)
		}
		log.Println("миграции применены")
	case "serve":
		if adminToken == "" {
			log.Fatal("не задан ADMIN_TOKEN для защищённых административных изменений")
		}
		redisOptions, err := redis.ParseURL(*redisURL)
		if err != nil {
			log.Fatalf("строка подключения к Redis: %v", err)
		}
		cache := redis.NewClient(redisOptions)
		defer cache.Close()
		if err := cache.Ping(ctx).Err(); err != nil {
			log.Fatalf("Redis недоступен: %v", err)
		}

		brokers := splitCSV(*kafkaBrokers)
		if len(brokers) == 0 || *kafkaTopic == "" {
			log.Fatal("нужно указать хотя бы один KAFKA_BROKERS и непустой KAFKA_TOPIC")
		}
		publisher := events.NewPublisher(pool, brokers, *kafkaTopic)
		defer func() {
			if err := publisher.Close(); err != nil {
				log.Printf("close Kafka publisher: %v", err)
			}
		}()
		go publisher.Run(ctx)

		srv := &http.Server{Addr: *addr, Handler: api.New(pool, cache, adminToken).Routes()}
		go func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			srv.Shutdown(shutdownCtx)
		}()
		log.Printf("сервер запущен на %s", *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	default:
		log.Fatalf("неизвестная команда %q (доступны: migrate, serve)", cmd)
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
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
