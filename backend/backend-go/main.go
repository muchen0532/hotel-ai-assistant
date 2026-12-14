package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

func env(key string, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	if err := godotenv.Load(); err != nil {
		log.Printf("加载.env失败: %v", err)
	}

	log.Printf("DATABASE_URL已配置: %t", os.Getenv("DATABASE_URL") != "")

	if err := serve(); err != nil {
		log.Fatal(err)
	}
}

func serve() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	startup, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	db, err := pgxpool.New(startup, strings.Replace(env("DATABASE_URL", "postgresql://postgres:postgres@localhost:5432/hotel_ai"), "postgresql+asyncpg://", "postgresql://", 1))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec(startup, schema); err != nil {
		return err
	}
	p := providers{
		http:    &http.Client{Timeout: 20 * time.Second},
		chatURL: env("DEEPSEEK_BASE_URL", "https://api.deepseek.com"), chatKey: os.Getenv("DEEPSEEK_API_KEY"), chatModel: env("DEEPSEEK_MODEL", "deepseek-chat"),
		embeddingURL: env("JINA_BASE_URL", "https://api.jina.ai/v1"), embeddingKey: os.Getenv("JINA_API_KEY"), embeddingModel: env("JINA_MODEL", "jina-embeddings-v3"),
		qdrantURL: env("QDRANT_URL", "http://"+env("QDRANT_HOST", "localhost")+":6333"), qdrantKey: os.Getenv("QDRANT_API_KEY"),
	}
	flow, err := buildFlow(ctx, p, p)
	if err != nil {
		return err
	}
	api := http.Server{Addr: env("LISTEN_ADDR", ":"+env("PORT", "8080")), Handler: server{store{db}, flow}.handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 55 * time.Second, IdleTimeout: 60 * time.Second}
	serving := make(chan error, 1)
	go func() { log.Printf("Go/Eino backend: %s", api.Addr); serving <- api.ListenAndServe() }()
	select {
	case err := <-serving:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		return api.Shutdown(shutdown)
	}
}
